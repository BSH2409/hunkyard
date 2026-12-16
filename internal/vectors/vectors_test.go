package vectors

import (
	"encoding/json"
	"os"
	"testing"
)

func TestEncodeMatchesTheReferenceModel(t *testing.T) {
	data, err := os.ReadFile("testdata/parity.json")
	if err != nil {
		t.Fatal(err)
	}
	var samples []struct {
		Text   string    `json:"text"`
		Vector []float32 `json:"vector"`
	}
	if err := json.Unmarshal(data, &samples); err != nil {
		t.Fatal(err)
	}
	for _, sample := range samples {
		got := Encode(sample.Text)
		if len(got) != Dimensions() {
			t.Fatalf("%q: %d dimensions, want %d", sample.Text, len(got), Dimensions())
		}
		zero := true
		for _, x := range sample.Vector {
			zero = zero && x == 0
		}
		if zero {
			for _, x := range got {
				if x != 0 {
					t.Fatalf("%q: want the zero vector", sample.Text)
				}
			}
			continue
		}
		if similarity := Cosine(got, sample.Vector); similarity < 0.99 {
			t.Errorf("%.40q: cosine with the reference %.4f, want at least 0.99", sample.Text, similarity)
		}
	}
}

func TestRelatedTextIsCloserThanUnrelatedText(t *testing.T) {
	rule := Encode("Start boolean predicate method names with a verb such as has or can.")
	related := Encode("rename this method so the predicate reads as a question")
	unrelated := Encode("check the disk usage on the backup server")
	if Cosine(rule, related) <= Cosine(rule, unrelated) {
		t.Fatalf("related %.3f, unrelated %.3f", Cosine(rule, related), Cosine(rule, unrelated))
	}
}

func BenchmarkEncodePrompt(b *testing.B) {
	prompt := "we recently deployed our app behind a tunnel, check the impact on the sync monitors and whether the workers slowed down"
	for b.Loop() {
		Encode(prompt)
	}
}
