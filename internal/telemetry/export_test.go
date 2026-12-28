package telemetry

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func fixedClock(t *testing.T, day string) {
	t.Helper()
	d, err := time.ParseInLocation(dateLayout, day, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	now = func() time.Time { return d.Add(12 * time.Hour) }
}

func writeDay(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(Dir(), name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeGzDay(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(Dir(), name))
	if err != nil {
		t.Fatal(err)
	}
	zw := gzip.NewWriter(f)
	zw.Write([]byte(content))
	zw.Close()
	f.Close()
}

func readBundle(t *testing.T, path string) map[string][]byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr)
	out := map[string][]byte{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(tr)
		out[h.Name] = b
	}
}

func TestExportBundle(t *testing.T) {
	setup(t, "1")
	fixedClock(t, "2026-12-05")
	writeGzDay(t, "events-2026-11-20.jsonl.gz", `{"kind":"command"}`+"\n"+`{"kind":"review"}`+"\n")
	writeDay(t, "events-2026-12-04.jsonl", `{"kind":"command"}`+"\n"+"not json\n"+`{"kind":"command"}`+"\n")
	writeDay(t, "events-2026-12-05.jsonl", `{"kind":"review"}`+"\n")
	out := filepath.Join(t.TempDir(), "bundle.tar.gz")

	got, err := Export(out, 0)
	if err != nil || got != out {
		t.Fatalf("Export = %q, %v", got, err)
	}
	if fi, _ := os.Stat(out); runtimeUnix() && fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", fi.Mode())
	}
	entries := readBundle(t, out)
	for _, name := range []string{"events-2026-11-20.jsonl.gz", "events-2026-12-04.jsonl", "events-2026-12-05.jsonl", "summary.json"} {
		if _, ok := entries[name]; !ok {
			t.Fatalf("missing %s in %v", name, keys(entries))
		}
	}
	var sum struct {
		Hunkyard, OS, Arch, Install, From, To string
		Counts                                map[string]int
	}
	raw := map[string]any{}
	json.Unmarshal(entries["summary.json"], &raw)
	for _, k := range []string{"hunkyard", "os", "arch", "install", "from", "to", "counts"} {
		if _, ok := raw[k]; !ok {
			t.Fatalf("summary lacks %q: %s", k, entries["summary.json"])
		}
	}
	json.Unmarshal(entries["summary.json"], &sum)
	if sum.From != "2026-11-20" || sum.To != "2026-12-05" || !reflect.DeepEqual(sum.Counts, map[string]int{"command": 3, "review": 2}) {
		t.Fatalf("summary = %+v", sum)
	}

	if _, err := Export(out, 1); err != nil {
		t.Fatal(err)
	}
	entries = readBundle(t, out)
	if len(entries) != 2 || entries["events-2026-12-05.jsonl"] == nil || entries["summary.json"] == nil {
		t.Fatalf("--days 1 entries = %v", keys(entries))
	}
}

func TestExportWhenOffStillExports(t *testing.T) {
	setup(t, "0")
	fixedClock(t, "2026-12-05")
	writeDay(t, "events-2026-12-05.jsonl", `{"kind":"command"}`+"\n")
	out := filepath.Join(t.TempDir(), "b.tar.gz")
	if _, err := Export(out, 0); err != nil {
		t.Fatal(err)
	}
	if readBundle(t, out)["events-2026-12-05.jsonl"] == nil {
		t.Fatal("existing file not exported while off")
	}
}

func TestStatus(t *testing.T) {
	cfg := setup(t, "")
	fixedClock(t, "2026-12-05")
	if s := Status(); s.Enabled || s.Source != "default" || s.Files != 0 {
		t.Fatalf("default = %+v", s)
	}
	os.WriteFile(cfg, []byte(`{"telemetry":true}`), 0o600)
	writeDay(t, "events-2026-12-04.jsonl", "aaaa\n")
	writeGzDay(t, "events-2026-11-01.jsonl.gz", "x")
	resetForTest()
	s := Status()
	if !s.Enabled || s.Source != "config" || s.Files != 2 || s.Oldest != "2026-11-01" || s.Newest != "2026-12-04" || s.Dir != Dir() {
		t.Fatalf("config = %+v", s)
	}
	setup(t, "0")
	fixedClock(t, "2026-12-05")
	if s := Status(); s.Enabled || s.Source != "env" {
		t.Fatalf("env = %+v", s)
	}
}

func TestSetEnabledInConfigKeepsKeysAndRefreshes(t *testing.T) {
	setup(t, "")
	home := os.Getenv("HOME")
	cfg := filepath.Join(home, ".hunkyard.config.json")
	configPath = func() string { return cfg }
	os.WriteFile(cfg, []byte(`{"port":1234}`), 0o600)
	if Enabled() {
		t.Fatal("enabled before on")
	}
	if err := SetEnabledInConfig(true); err != nil {
		t.Fatal(err)
	}
	if !Enabled() {
		t.Fatal("cache not refreshed after on")
	}
	var m map[string]any
	data, _ := os.ReadFile(cfg)
	json.Unmarshal(data, &m)
	if m["port"] != float64(1234) || m["telemetry"] != true {
		t.Fatalf("config = %s", data)
	}
}

func keys(m map[string][]byte) []string {
	var k []string
	for n := range m {
		k = append(k, n)
	}
	return k
}

func runtimeUnix() bool { return filepath.Separator == '/' }

func TestUsageSummarySeparatesReadsFromDelivery(t *testing.T) {
	setup(t, "0")
	fixedClock(t, "2026-12-05")
	writeGzDay(t, "events-2026-11-20.jsonl.gz", "{\"kind\":\"hook\"}\n")
	writeDay(t, "events-2026-12-05.jsonl", `{"kind":"delivery","trigger":"prompt","rules":0,"tokens":0}
{"kind":"delivery","trigger":"edit","rules":3,"restored":2,"tokens":50,"omitted":8,"by_pack":{"shared-testing":{"rules":3,"tokens":40}}}
{"kind":"delivery","trigger":"pack_show","rules":2,"tokens":35,"by_pack":{"shared-testing":{"rules":2,"tokens":30}}}
{"kind":"delivery","trigger":"pack_show","rules":2,"tokens":35,"session":"012345abcdef","pack_read_scope":"topic","pack_topic":"test-strategy","by_pack":{"shared-testing":{"rules":2,"tokens":30}}}
{"kind":"pack_hint","packs":{"shared-testing":1}}
{"kind":"pack_hint_decision","outcome":"blocked","blocked_candidates":{"pack_missing":2}}
{"kind":"pack_hint_decision","outcome":"no_match"}
{"kind":"pack_shadow","live_mode":"pull","shadow_mode":"push","hint_outcome":"push_mode","selection_evaluated":true,"live_hint_tokens":16,"shadow_pack_rules":2,"added_rules":2,"shadow_rule_tokens":50}
{"kind":"pack_shadow","live_mode":"pull","shadow_mode":"push","hint_outcome":"push_mode"}
{"kind":"prompt_choice","delivery":"past-prompts","choice":"scored","held_back":3,"held_back_unjudged":1}
{"kind":"prompt_choice","delivery":"past-prompts","choice":"scored","held_back":2,"held_back_unjudged":0}
{"kind":"prompt_choice","delivery":"past-prompts","choice":"no_model"}
{"kind":"rule_coverage","delivery":"past-prompts","choice":"scored","layer":"own","prompts":4,"needed":6,"in_context":5}
{"kind":"rule_coverage","delivery":"past-prompts","choice":"scored","layer":"own","prompts":1,"needed":2,"in_context":0}
bad json
`)
	summary, err := Summarize(1)
	if err != nil {
		t.Fatal(err)
	}
	if summary.From != "2026-12-05" || summary.To != summary.From || !reflect.DeepEqual(summary.Counts, map[string]int{"delivery": 4, "pack_hint": 1, "pack_hint_decision": 2, "pack_shadow": 2, "prompt_choice": 3, "rule_coverage": 2}) {
		t.Fatalf("wrong window: %+v", summary)
	}
	if summary.PackHintDecisions["blocked"] != 1 || summary.PackHintDecisions["no_match"] != 1 || summary.PackHintBlocks["pack_missing"] != 2 {
		t.Fatalf("hint decisions or candidate blocks missing: %+v", summary)
	}
	if got := summary.PackShadow["pull:push"]; got.Evaluations != 2 || got.SelectionEvaluations != 1 || got.AddedRules != 2 ||
		got.LiveHintTokens != 16 || got.ShadowRuleTokens != 50 || got.ShadowPackRules != 2 || got.HintOutcomes["push_mode"] != 2 {
		t.Fatalf("shadow usage: %+v", got)
	}
	if got := summary.PromptChoices["past-prompts:scored"]; got == nil || *got != (promptChoiceUsage{Prompts: 2, HeldBack: 5, HeldBackUnjudged: 1}) || summary.PromptChoices["past-prompts:no_model"].Prompts != 1 {
		t.Fatalf("prompt choices: %+v", got)
	}
	if got := summary.RuleCoverage["past-prompts:scored:own"]; got == nil || *got != (ruleCoverageUsage{Prompts: 5, Needed: 8, InContext: 5}) {
		t.Fatalf("rule coverage: %+v", got)
	}
	if got := summary.Delivery["prompt"]; got.Events != 1 || got.WithRules != 0 {
		t.Fatalf("empty prompt: %+v", got)
	}
	if got := summary.Delivery["edit"]; got.WithOmissions != 1 || got.OmittedRules != 8 || got.Rules != 3 || got.RestoredRules != 2 || got.EstimatedTokens != 50 {
		t.Fatalf("edit delivery: %+v", got)
	}
	if got := summary.Packs["shared-testing"]; got.Suggested != 1 || got.Deliveries != 3 || got.Rules != 7 || got.EstimatedTokens != 100 ||
		got.Reads != 2 || got.TopicReads != 1 || got.UnknownScopeReads != 1 || got.AttributedReads != 1 || got.Topics["test-strategy"] != 1 {
		t.Fatalf("pack usage: %+v", got)
	}
}

func TestUsageSummaryLifecycleOutcomes(t *testing.T) {
	setup(t, "0")
	fixedClock(t, "2026-12-05")
	writeDay(t, "events-2026-12-05.jsonl", `{"kind":"tool_result","category":"edit","outcome":"succeeded"}
{"kind":"tool_result","category":"verification","outcome":"failed"}
{"kind":"model_request","outcome":"completed","token_usage":{"input_tokens":12,"output_tokens":3}}
{"kind":"model_request","outcome":"failed","token_usage":{"input_tokens":2}}
{"kind":"model_request","outcome":"cancelled"}
`)
	summary, err := Summarize(1)
	if err != nil {
		t.Fatal(err)
	}
	if summary.ToolResults["edit"]["succeeded"] != 1 || summary.ToolResults["verification"]["failed"] != 1 {
		t.Fatalf("tool results: %+v", summary.ToolResults)
	}
	model := summary.ModelRequests
	if model == nil || model.WithTokenUsage != 2 || model.Outcomes["cancelled"] != 1 || model.Tokens["input_tokens"] != 14 || model.Tokens["output_tokens"] != 3 {
		t.Fatalf("model usage: %+v", model)
	}
}
