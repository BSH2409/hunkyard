package preferences

import (
	"errors"
	"math"
	"os"
	"slices"
	"strings"
	"time"
)

const (
	projectLayerMinExamples = 40
	projectLayerL2          = 0.03
	projectLayerEpochs      = 150
)

// retrainProjectLayer keeps a layer trained on the project's labels only while,
// on held-out prompts neither layer saw, it scores at least as well as the
// global layer alone.
func (pass *learningPass) retrainProjectLayer(key string, prompts []loggedPrompt, labels []promptLabel) error {
	if pass.globalLayer == nil {
		return nil
	}
	kinds := kindsByPrompt(labels)
	var examples []requestTypeExample
	slices.SortStableFunc(prompts, func(a, b loggedPrompt) int { return strings.Compare(a.At, b.At) })
	for _, prompt := range prompts {
		if labelled, ok := kinds[prompt.ID]; ok {
			keyword, _ := classifyRequest(prompt.Prompt, prompt.Reply)
			examples = append(examples, requestTypeExample{prompt: prompt.Prompt, reply: prompt.Reply, patternType: keyword, class: slices.Index(requestTypes, labelled)})
		}
	}
	path := pass.store.learningProjectPath(key, "layer.bin")
	drop := func() error {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if len(examples) < projectLayerMinExamples {
		return drop()
	}
	pass.run.Counts.Trained++
	held := max(10, len(examples)/5)
	train, test := examples[:len(examples)-held], examples[len(examples)-held:]
	encoded, err := pass.trainProjectLayer(train)
	if err != nil {
		return err
	}
	candidate, err := decodeRequestTypeLayer(encoded)
	if err != nil {
		return err
	}
	if requestTypeRuleF1(pass.globalLayer, candidate, test) < requestTypeRuleF1(pass.globalLayer, nil, test) {
		return drop()
	}
	pass.run.Counts.Adopted++
	if encoded, err = pass.trainProjectLayer(examples); err != nil {
		return err
	}
	return atomicReplace(path, encoded)
}

func (pass *learningPass) trainProjectLayer(examples []requestTypeExample) ([]byte, error) {
	header := requestTypeLayerHeader{Version: "project", TrainedAt: pass.now.UTC().Format(time.RFC3339)}
	return trainRequestTypeLayer(header, examples,
		func(example requestTypeExample) map[string]float64 { return requestTypeFeatures(example, nil, true) },
		func(example requestTypeExample) []float64 { return requestTypeLogits(pass.globalLayer, nil, example) },
		projectLayerL2, projectLayerEpochs)
}

func (s *Store) loadProjectLayer(key string) (*requestTypeLayer, error) {
	data, err := regularFile(s.learningProjectPath(key, "layer.bin"))
	if err != nil {
		return nil, err
	}
	return decodeRequestTypeLayer(data)
}

// Scored by the rules each prediction would send rather than type accuracy:
// confusing two types that share rules costs nothing.
func requestTypeRuleF1(global, project *requestTypeLayer, examples []requestTypeExample) float64 {
	var sent, needed, right float64
	for _, example := range examples {
		predicted, _ := predictRequestType(global, project, example.prompt, example.reply)
		want := requestTypeRules[requestTypes[example.class]]
		got := requestTypeRules[predicted]
		sent += float64(len(got))
		needed += float64(len(want))
		for _, rule := range got {
			if slices.Contains(want, rule) {
				right++
			}
		}
	}
	if sent == 0 || needed == 0 || right == 0 {
		return 0
	}
	precision, recall := right/sent, right/needed
	return math.Round(2*precision*recall/(precision+recall)*1000) / 1000
}
