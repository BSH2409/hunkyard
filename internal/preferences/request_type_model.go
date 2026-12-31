package preferences

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
)

// The order is part of the encoded layer format.
var requestTypes = []string{requestSteering, requestQuestion, requestInvestigate, requestImplement, requestReview, requestOperate, requestPlan, requestWrite}

// The global layer ships in the binary; each project adds a layer trained
// on this machine's own prompts.
//
//go:embed assets/request-types.bin
var encodedGlobalLayer []byte

const requestTypeLayerMagic = "HYIM1"

// Only the global layer limits its words to Vocabulary.
type requestTypeLayerHeader struct {
	Version    string    `json:"version"`
	TrainedAt  string    `json:"trained_at"`
	Examples   int       `json:"examples"`
	Vocabulary []string  `json:"vocabulary,omitempty"`
	Bias       []float64 `json:"bias"`
	Scale      float64   `json:"scale"`
}

// Names stay sorted for binary search, so decoding builds no map.
type requestTypeLayer struct {
	requestTypeLayerHeader
	names   []string
	weights []int16
	allowed map[string]bool
}

type requestTypeExample struct {
	prompt, reply, patternType string
	class                      int
}

var (
	globalLayerOnce sync.Once
	globalLayer     *requestTypeLayer
)

// Decoded on first use so only prompts the keyword patterns miss pay for it.
func loadGlobalLayer() *requestTypeLayer {
	globalLayerOnce.Do(func() {
		globalLayer, _ = decodeRequestTypeLayer(encodedGlobalLayer)
	})
	return globalLayer
}

func encodeRequestTypeLayer(header requestTypeLayerHeader, weights map[string][]float64) ([]byte, error) {
	names := make([]string, 0, len(weights))
	top := 0.0
	for name, ws := range weights {
		if strings.ContainsRune(name, '\n') {
			continue
		}
		names = append(names, name)
		for _, w := range ws {
			top = max(top, math.Abs(w))
		}
	}
	sort.Strings(names)
	header.Scale = max(top, 1e-9) / math.MaxInt16
	encodedHeader, err := json.Marshal(header)
	if err != nil {
		return nil, err
	}
	blob := strings.Join(names, "\n")
	var out bytes.Buffer
	out.WriteString(requestTypeLayerMagic)
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(encodedHeader)))
	out.Write(encodedHeader)
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(blob)))
	out.WriteString(blob)
	quantized := make([]int16, 0, len(names)*len(requestTypes))
	for _, name := range names {
		for _, w := range weights[name] {
			quantized = append(quantized, int16(math.Round(w/header.Scale)))
		}
	}
	_ = binary.Write(&out, binary.LittleEndian, quantized)
	return out.Bytes(), nil
}

func decodeRequestTypeLayer(data []byte) (*requestTypeLayer, error) {
	invalid := errors.New("invalid request type layer")
	if !bytes.HasPrefix(data, []byte(requestTypeLayerMagic)) {
		return nil, invalid
	}
	data = data[len(requestTypeLayerMagic):]
	section := func() ([]byte, bool) {
		if len(data) < 4 {
			return nil, false
		}
		size := binary.LittleEndian.Uint32(data)
		if uint64(len(data)-4) < uint64(size) {
			return nil, false
		}
		part := data[4 : 4+size]
		data = data[4+size:]
		return part, true
	}
	encodedHeader, ok := section()
	if !ok {
		return nil, invalid
	}
	layer := &requestTypeLayer{}
	if json.Unmarshal(encodedHeader, &layer.requestTypeLayerHeader) != nil || len(layer.Bias) != len(requestTypes) {
		return nil, invalid
	}
	blob, ok := section()
	if !ok {
		return nil, invalid
	}
	if len(blob) > 0 {
		layer.names = strings.Split(string(blob), "\n")
	}
	if len(data) != 2*len(layer.names)*len(requestTypes) {
		return nil, invalid
	}
	layer.weights = make([]int16, len(data)/2)
	for i := range layer.weights {
		layer.weights[i] = int16(binary.LittleEndian.Uint16(data[2*i:]))
	}
	if len(layer.Vocabulary) > 0 {
		layer.allowed = make(map[string]bool, len(layer.Vocabulary))
		for _, word := range layer.Vocabulary {
			layer.allowed[word] = true
		}
	}
	return layer, nil
}

var (
	pullLink           = regexp.MustCompile(`https?://\S+/pull/\d+\S*`)
	webLink            = regexp.MustCompile(`https?://\S+|\[(?:repository_)?url\]`)
	requestWordPattern = regexp.MustCompile(`[a-z][a-z']*|[0-9]+`)
)

func requestWords(text string) []string {
	text = pullLink.ReplaceAllString(strings.ToLower(text), " pulllink ")
	text = webLink.ReplaceAllString(text, " weblink ")
	var out []string
	for _, word := range requestWordPattern.FindAllString(text, -1) {
		if word[0] >= '0' && word[0] <= '9' {
			out = append(out, "number")
			continue
		}
		word = strings.Trim(word, "'")
		for _, suffix := range []string{"ations", "ation", "ings", "ing", "ies", "ied", "es", "ed", "s"} {
			if strings.HasSuffix(word, suffix) && len(word)-len(suffix) >= 4 {
				word = word[:len(word)-len(suffix)]
				break
			}
		}
		if word != "" {
			out = append(out, word)
		}
	}
	return out
}

func replyOffer(reply string) string {
	if len(reply) > replyOfferWindow {
		reply = reply[len(reply)-replyOfferWindow:]
	}
	offers := agentOffer.FindAllStringSubmatch(reply, -1)
	if len(offers) == 0 {
		return ""
	}
	return offers[len(offers)-1][1]
}

// Character grams come only from allowed words while training, so weights
// exist only for grams of shared words, and from every word when
// predicting, so a misspelling still reaches them.
func requestTypeFeatures(example requestTypeExample, allowed map[string]bool, training bool) map[string]float64 {
	features := map[string]float64{"kw:" + example.patternType: 1}
	isShared := func(word string) bool { return allowed == nil || allowed[word] }
	text := strings.TrimSpace(example.prompt)
	words := requestWords(text)
	addWordFeatures(features, words, isShared, training)
	features[lengthFeature(len(words))] = 1
	if strings.HasSuffix(text, "?") {
		features["q"] = 1
	}
	if example.reply == "" {
		features["noreply"] = 1
		return features
	}
	if strings.HasSuffix(strings.TrimSpace(example.reply), "?") {
		features["rq"] = 1
	}
	for _, word := range requestWords(replyOffer(example.reply)) {
		if isShared(word) {
			features["o:"+word] = 1
		}
	}
	return features
}

func addWordFeatures(features map[string]float64, words []string, isShared func(string) bool, training bool) {
	for i, word := range words {
		if isShared(word) {
			features["w:"+word] = 1
			if i+1 < len(words) && isShared(words[i+1]) {
				features["b:"+word+"_"+words[i+1]] = 1
			}
		}
		if training && !isShared(word) {
			continue
		}
		padded := "<" + word + ">"
		for n := 3; n <= 4; n++ {
			for start := 0; start+n <= len(padded); start++ {
				features["c:"+padded[start:start+n]] = 1
			}
		}
	}
	if len(words) > 0 && isShared(words[0]) {
		features["f:"+words[0]] = 1
		if len(words) > 1 && isShared(words[1]) {
			features["f2:"+words[0]+"_"+words[1]] = 1
		}
	}
}

func lengthFeature(words int) string {
	switch {
	case words <= 3:
		return "len:1"
	case words <= 8:
		return "len:2"
	case words <= 25:
		return "len:3"
	}
	return "len:4"
}

// logits sums the features in name order: training divides each gradient by
// its size, so a layer trained on top of this one would turn a difference in
// rounding into a different layer.
func (l *requestTypeLayer) logits(features map[string]float64, into []float64) {
	k := len(requestTypes)
	for c := range into {
		into[c] += l.Bias[c]
	}
	for _, name := range slices.Sorted(maps.Keys(features)) {
		index, found := slices.BinarySearch(l.names, name)
		if !found {
			continue
		}
		for c := range into {
			into[c] += float64(l.weights[index*k+c]) * l.Scale * features[name]
		}
	}
}

func requestTypeLogits(global, project *requestTypeLayer, example requestTypeExample) []float64 {
	out := make([]float64, len(requestTypes))
	global.logits(requestTypeFeatures(example, global.allowed, false), out)
	if project != nil {
		project.logits(requestTypeFeatures(example, nil, false), out)
	}
	return out
}

// A keyword pattern match wins over the model.
func predictRequestType(global, project *requestTypeLayer, prompt, reply string) (kind, source string) {
	kind, _ = classifyRequest(prompt, reply)
	if matchesRequestTypePattern(prompt) || global == nil {
		return kind, "keyword"
	}
	logits := requestTypeLogits(global, project, requestTypeExample{prompt: prompt, reply: reply, patternType: kind})
	source = "model"
	if project != nil {
		source = "project"
	}
	return requestTypes[argmax(logits)], source
}

// requestTypeOf reads the model's layers only for a prompt no keyword pattern
// matches.
func (s *Store) requestTypeOf(repo, prompt, reply string) string {
	if matchesRequestTypePattern(prompt) {
		kind, _ := classifyRequest(prompt, reply)
		return kind
	}
	project, _ := s.loadProjectLayer(learningProjectKey(repo))
	kind, _ := predictRequestType(loadGlobalLayer(), project, prompt, reply)
	return kind
}

func argmax(values []float64) int {
	best := 0
	for i := range values {
		if values[i] > values[best] {
			best = i
		}
	}
	return best
}

func matchesRequestTypePattern(prompt string) bool {
	text := strings.TrimSpace(prompt)
	return slices.ContainsFunc(requestTypePatterns, func(candidate struct {
		kind    string
		pattern *regexp.Regexp
	}) bool {
		return candidate.pattern.MatchString(text)
	})
}

// Weights under a thousandth are dropped to keep stored layers small.
func trainRequestTypeLayer(header requestTypeLayerHeader, examples []requestTypeExample, featurize func(requestTypeExample) map[string]float64, base func(requestTypeExample) []float64, l2 float64, epochs int) ([]byte, error) {
	k := len(requestTypes)
	encoded := make([]map[string]float64, len(examples))
	index := map[string]int{}
	for i, example := range examples {
		encoded[i] = featurize(example)
		for name := range encoded[i] {
			index[name] = 0
		}
	}
	names := make([]string, 0, len(index))
	for name := range index {
		names = append(names, name)
	}
	sort.Strings(names)
	for i, name := range names {
		index[name] = i
	}
	features := make([][]indexedFeature, len(examples))
	bases := make([][]float64, len(examples))
	for i, example := range examples {
		for name, value := range encoded[i] {
			features[i] = append(features[i], indexedFeature{index[name], value})
		}
		slices.SortFunc(features[i], func(a, b indexedFeature) int { return a.index - b.index })
		if base != nil {
			bases[i] = base(example)
		}
	}
	weights, history := make([][]float64, len(names)), make([][]float64, len(names))
	for i := range weights {
		weights[i], history[i] = make([]float64, k), make([]float64, k)
	}
	bias, biasHistory := make([]float64, k), make([]float64, k)
	for range epochs {
		gradients, biasGradient := requestTypeGradients(examples, features, bases, weights, bias)
		for i := range weights {
			adaGradStep(weights[i], gradients[i], history[i], l2)
		}
		adaGradStep(bias, biasGradient, biasHistory, 0)
	}
	kept := map[string][]float64{}
	for i, ws := range weights {
		if slices.ContainsFunc(ws, func(w float64) bool { return math.Abs(w) >= 1e-3 }) {
			kept[names[i]] = ws
		}
	}
	header.Examples, header.Bias = len(examples), bias
	return encodeRequestTypeLayer(header, kept)
}

// Training sums features in index order so retraining on the same prompts
// gives the same layer.
type indexedFeature struct {
	index int
	value float64
}

func requestTypeGradients(examples []requestTypeExample, features [][]indexedFeature, bases [][]float64, weights [][]float64, bias []float64) ([][]float64, []float64) {
	k := len(requestTypes)
	n := float64(len(examples))
	gradients := make([][]float64, len(weights))
	biasGradient := make([]float64, k)
	scores := make([]float64, k)
	for i, example := range examples {
		copy(scores, bias)
		for c := range scores {
			if bases[i] != nil {
				scores[c] += bases[i][c]
			}
		}
		for _, feature := range features[i] {
			for c := range scores {
				scores[c] += weights[feature.index][c] * feature.value
			}
		}
		for c, p := range softmax(scores) {
			if c == example.class {
				p--
			}
			p /= n
			biasGradient[c] += p
			for _, feature := range features[i] {
				if gradients[feature.index] == nil {
					gradients[feature.index] = make([]float64, k)
				}
				gradients[feature.index][c] += p * feature.value
			}
		}
	}
	return gradients, biasGradient
}

func adaGradStep(values, gradient, history []float64, l2 float64) {
	for c := range values {
		step := l2 * values[c]
		if gradient != nil {
			step += gradient[c]
		}
		history[c] += step * step
		if history[c] > 0 {
			values[c] -= 0.5 * step / math.Sqrt(history[c])
		}
	}
}

func softmax(scores []float64) []float64 {
	top := slices.Max(scores)
	out := make([]float64, len(scores))
	sum := 0.0
	for i, s := range scores {
		out[i] = math.Exp(s - top)
		sum += out[i]
	}
	for i := range out {
		out[i] /= sum
	}
	return out
}
