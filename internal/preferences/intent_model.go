package preferences

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
)

// packShadowIntentModel is the shadow arm that reads the request type the
// way the intent arm does when a keyword pattern matches, and with a
// learned model when none does. The model is a global layer embedded in
// the binary plus, per project, a layer the twice-daily intent-model job trains
// from this machine's own prompts.
const packShadowIntentModel = "intent-model"

// intentClasses are the request types in the order a layer's weights list them.
var intentClasses = []string{requestSteering, requestQuestion, requestInvestigate, requestImplement, requestReview, requestOperate, requestPlan, requestWrite}

//go:embed assets/intent-model-global.bin
var encodedGlobalIntentLayer []byte

// intentLayerMagic starts an encoded layer: then the header's length and
// JSON, the length and bytes of the sorted, newline-separated feature
// names, and each name's weights as int16 times the header's scale.
const intentLayerMagic = "HYIM1"

// intentLayerHeader describes a layer. A project layer adds its logits to
// the global layer's; only the global layer limits its words to Vocabulary.
type intentLayerHeader struct {
	Version    string    `json:"version"`
	TrainedAt  string    `json:"trained_at"`
	Examples   int       `json:"examples"`
	Vocabulary []string  `json:"vocabulary,omitempty"`
	Bias       []float64 `json:"bias"`
	Scale      float64   `json:"scale"`
}

// intentLayer is one logistic layer over the prompt's features, as decoded:
// names stay sorted so a lookup is a binary search, with no map to build.
type intentLayer struct {
	intentLayerHeader
	names   []string
	weights []int16
	allowed map[string]bool
}

// intentExample is one prompt as the model reads it.
type intentExample struct {
	prompt, reply, keyword string
	class                  int
}

var (
	globalIntentLayerOnce sync.Once
	globalIntentLayer     *intentLayer
)

// loadGlobalIntentLayer decodes the embedded layer on first use, so only
// prompts the keyword patterns miss pay for it.
func loadGlobalIntentLayer() *intentLayer {
	globalIntentLayerOnce.Do(func() {
		globalIntentLayer, _ = decodeIntentLayer(encodedGlobalIntentLayer)
	})
	return globalIntentLayer
}

// encodeIntentLayer writes a layer's header and weights in the encoded form.
func encodeIntentLayer(header intentLayerHeader, weights map[string][]float64) ([]byte, error) {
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
	out.WriteString(intentLayerMagic)
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(encodedHeader)))
	out.Write(encodedHeader)
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(blob)))
	out.WriteString(blob)
	quantized := make([]int16, 0, len(names)*len(intentClasses))
	for _, name := range names {
		for _, w := range weights[name] {
			quantized = append(quantized, int16(math.Round(w/header.Scale)))
		}
	}
	_ = binary.Write(&out, binary.LittleEndian, quantized)
	return out.Bytes(), nil
}

// decodeIntentLayer reads an encoded layer, refusing one that is cut short
// or whose shape does not match the request types.
func decodeIntentLayer(data []byte) (*intentLayer, error) {
	invalid := errors.New("invalid intent layer")
	if !bytes.HasPrefix(data, []byte(intentLayerMagic)) {
		return nil, invalid
	}
	data = data[len(intentLayerMagic):]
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
	layer := &intentLayer{}
	if json.Unmarshal(encodedHeader, &layer.intentLayerHeader) != nil || len(layer.Bias) != len(intentClasses) {
		return nil, invalid
	}
	blob, ok := section()
	if !ok {
		return nil, invalid
	}
	if len(blob) > 0 {
		layer.names = strings.Split(string(blob), "\n")
	}
	if len(data) != 2*len(layer.names)*len(intentClasses) {
		return nil, invalid
	}
	layer.weights = make([]int16, len(layer.names)*len(intentClasses))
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
	intentPullLink = regexp.MustCompile(`https?://\S+/pull/\d+\S*`)
	intentWebLink  = regexp.MustCompile(`https?://\S+|\[(?:repository_)?url\]`)
	intentWord     = regexp.MustCompile(`[a-z][a-z']*|[0-9]+`)
)

// intentWords lower-cases the text, names links and numbers by kind, and
// strips the commonest English suffixes.
func intentWords(text string) []string {
	text = intentPullLink.ReplaceAllString(strings.ToLower(text), " pulllink ")
	text = intentWebLink.ReplaceAllString(text, " weblink ")
	var out []string
	for _, word := range intentWord.FindAllString(text, -1) {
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

// replyOffer is the action the end of the agent's reply offers, or "".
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

// intentFeatures are the binary features of a prompt: its words, word
// pairs and first words, character grams, length, question marks, the
// keyword type, and the words of the action the previous reply offered.
// With allowed set, words outside it are left out; character grams come
// only from allowed words while training, so weights exist only for grams
// of shared words, and from every word when predicting, so a misspelling
// still reaches them.
func intentFeatures(example intentExample, allowed map[string]bool, training bool) map[string]float64 {
	features := map[string]float64{"kw:" + example.keyword: 1}
	isShared := func(word string) bool { return allowed == nil || allowed[word] }
	text := strings.TrimSpace(example.prompt)
	words := intentWords(text)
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
	for _, word := range intentWords(replyOffer(example.reply)) {
		if isShared(word) {
			features["o:"+word] = 1
		}
	}
	return features
}

// addWordFeatures adds the prompt's shared words, word pairs and first
// words, and the character grams of its words.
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

// lengthFeature names the prompt's length band in words.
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

func (l *intentLayer) logits(features map[string]float64, into []float64) {
	k := len(intentClasses)
	for c := range into {
		into[c] += l.Bias[c]
	}
	for name, value := range features {
		index, found := slices.BinarySearch(l.names, name)
		if !found {
			continue
		}
		for c := range into {
			into[c] += float64(l.weights[index*k+c]) * l.Scale * value
		}
	}
}

// intentLogits are the global layer's logits for the example plus the
// project layer's, when there is one.
func intentLogits(global, project *intentLayer, example intentExample) []float64 {
	out := make([]float64, len(intentClasses))
	global.logits(intentFeatures(example, global.allowed, false), out)
	if project != nil {
		project.logits(intentFeatures(example, nil, false), out)
	}
	return out
}

// predictRequestType is the intent-model arm's request type: the keyword
// type when a pattern matched the prompt, else the class the model's
// layers rank first. source says which: keyword, model or project.
func predictRequestType(global, project *intentLayer, prompt, reply string) (kind, source string) {
	kind, _ = classifyRequest(prompt, reply)
	if matchesRequestTypePattern(prompt) || global == nil {
		return kind, "keyword"
	}
	logits := intentLogits(global, project, intentExample{prompt: prompt, reply: reply, keyword: kind})
	source = "model"
	if project != nil {
		source = "project"
	}
	return intentClasses[argmax(logits)], source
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

// matchesRequestTypePattern is whether one of the request-type patterns matched
// the prompt, rather than the length fallback naming its type.
func matchesRequestTypePattern(prompt string) bool {
	text := strings.TrimSpace(prompt)
	return slices.ContainsFunc(requestTypePatterns, func(candidate struct {
		kind    string
		pattern *regexp.Regexp
	}) bool {
		return candidate.pattern.MatchString(text)
	})
}

// trainIntentLayer fits a logistic layer with AdaGrad and L2 on top of the
// base logits, when base is set, and returns it encoded. Weights under a
// thousandth are dropped, which keeps a stored layer small.
func trainIntentLayer(header intentLayerHeader, examples []intentExample, featurize func(intentExample) map[string]float64, base func(intentExample) []float64, l2 float64, epochs int) ([]byte, error) {
	k := len(intentClasses)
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
		gradients, biasGradient := intentGradients(examples, features, bases, weights, bias)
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
	return encodeIntentLayer(header, kept)
}

// indexedFeature is a feature by its index in the sorted names of the
// training set. Training sums features in index order, so a layer trained
// twice on the same prompts comes out the same.
type indexedFeature struct {
	index int
	value float64
}

// intentGradients is one epoch's mean gradient of the log loss, for each
// feature's weights and for the bias.
func intentGradients(examples []intentExample, features [][]indexedFeature, bases [][]float64, weights [][]float64, bias []float64) ([][]float64, []float64) {
	k := len(intentClasses)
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

// adaGradStep moves each value against its gradient plus the L2 penalty,
// scaled by its accumulated squared gradients. A nil gradient is zero.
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
