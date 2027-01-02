package statusline

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/testutil"
	"github.com/BSH2409/hunkyard/internal/tools"
)

func settings(pairs ...string) tools.Switches {
	options := map[string]string{}
	for i := 0; i < len(pairs); i += 2 {
		options[pairs[i]] = pairs[i+1]
	}
	return tools.Switches{Options: options}
}

func plain(lines []termui.Line) string {
	var rows []string
	for _, line := range lines {
		var text strings.Builder
		for _, span := range line {
			text.WriteString(span.Text)
		}
		rows = append(rows, text.String())
	}
	return strings.Join(rows, "\n")
}

func preview(pairs ...string) string {
	return plain(Preview(settings(pairs...), Scene{Command: "(your command)"}, Terminal{}))
}

func TestEveryItemIsDrawnAndOnlyThose(t *testing.T) {
	for _, choice := range tools.StatuslineItemChoices {
		_, isDrawn := items[choice.Value]
		arranges := choice.Value == tools.SecondLine || choice.Value == tools.ThirdLine || choice.Value == tools.RightEdge || choice.Value == hunkyardItem
		if isDrawn == arranges {
			t.Errorf("%s: drawn %v", choice.Value, isDrawn)
		}
		for _, icons := range []string{"none", "emoji", "nerd-font"} {
			text := preview(tools.StatuslineItems, choice.Value, tools.StatuslineIcons, icons, tools.StatuslineText, "mine", tools.StatuslineCommand, "date")
			if isDrawn && (strings.TrimSpace(text) == "" || strings.Contains(text, "\n")) {
				t.Errorf("%s with %s icons: %q", choice.Value, icons, text)
			}
		}
	}
	if len(items)+4 != len(tools.StatuslineItemChoices) {
		t.Errorf("%d items drawn, %d in the list", len(items), len(tools.StatuslineItemChoices))
	}
}

func TestTheLineFollowsTheOptions(t *testing.T) {
	const many = "model, folder, branch, changes, context, five-hours, cost"
	for _, test := range []struct {
		options []string
		want    string
	}{
		{nil, "◆ Hunkyard: 12 rules · 4 pending · maint in 9h · polish in 4h"},
		{[]string{tools.StatuslineHunkyard, "short"}, "◆ Hunkyard: 12 rules · 4 pending"},
		{[]string{tools.StatuslineItems, many}, "Opus 5.6 │ shop │ main │ ✓2 ~3 ?1 │ context 42% │ 5h 78% │ $3.20"},
		{[]string{tools.StatuslineItems, "cost, model", tools.StatuslineSeparator, "dot"}, "$3.20 · Opus 5.6"},
		{[]string{tools.StatuslineItems, "model-effort, cost"}, "Opus 5.6 · high │ $3.20"},
		{[]string{tools.StatuslineItems, "context, pull-request", tools.StatuslineLabels, "off"}, "42% │ #42 approved"},
		{[]string{tools.StatuslineItems, "context", tools.StatuslineBar, "blocks", tools.StatuslineBarWidth, "10"}, "context ████░░░░░░ 42%"},
		{[]string{tools.StatuslineItems, "five-hours, week, cache", tools.StatuslineResets, "on"}, "5h 78% (2h 10m) │ week 18% (3d 5h) │ cache 87% (4m)"},
		{[]string{tools.StatuslineItems, "folder", tools.StatuslineFolder, "short"}, "~/p/shop"},
		{[]string{tools.StatuslineItems, "folder", tools.StatuslineFolder, "full"}, "~/projects/shop"},
		{[]string{tools.StatuslineItems, "model, second-line, context, third-line"}, "Opus 5.6\ncontext 42%"},
		{[]string{tools.StatuslineItems, "tokens, cost-rate, lines, duration, sync"}, "84k/200k │ $2.67/h │ +156 -23 │ 1h 12m │ ↑1 ↓2"},
		{[]string{tools.StatuslineItems, "clock", tools.StatuslineClock, "12h"}, "12:00 AM"},
		{[]string{tools.StatuslineItems, "model, cost", tools.StatuslineStyle, "pills"}, " Opus 5.6   $3.20 "},
	} {
		if got := preview(test.options...); got != test.want {
			t.Errorf("%q:\n got %q\nwant %q", test.options, got, test.want)
		}
	}
}

func TestWhatClaudeCodeLeavesOutIsLeftOut(t *testing.T) {
	var all []string
	for _, choice := range tools.StatuslineItemChoices {
		if choice.Value != "clock" {
			all = append(all, choice.Value)
		}
	}
	for _, input := range []string{"", "{", "{}", `{"context_window":{"used_percentage":null},"rate_limits":{"five_hour":{}},"prompt_cache":{"warm":true,"hit_ratio":null}}`} {
		if lines := Draw(settings(tools.StatuslineItems, strings.Join(all, ", ")), ReadSession([]byte(input)), Surroundings{}, Terminal{}); len(lines) != 0 {
			t.Errorf("%s: %q", input, plain(lines))
		}
	}
	odd := ReadSession([]byte(`{"model":{"display_name":"Opus"},"version":7,"effort":"high"}`))
	if got := plain(Draw(settings(tools.StatuslineItems, "model"), odd, Surroundings{}, Terminal{})); got != "Opus" {
		t.Errorf("with fields of another type: %q", got)
	}
}

func TestColoursFollowTheThemeTheLimitAndTheUser(t *testing.T) {
	printed := func(terminal Terminal, pairs ...string) string {
		return Printed(Preview(settings(pairs...), Scene{}, terminal)[0])
	}
	trueColor := Terminal{HasTrueColor: true}
	for _, test := range []struct {
		name, got, want string
	}{
		{"no theme", printed(trueColor, tools.StatuslineItems, "model"), "Opus 5.6"},
		{"Hunkyard alone", printed(trueColor), "◆ Hunkyard: 12 rules · 4 pending · maint in 9h · polish in 4h"},
		{"amber", printed(trueColor, tools.StatuslineItems, "five-hours"), "\x1b[33m5h 78%\x1b[22;39m"},
		{"red", printed(trueColor, tools.StatuslineItems, "five-hours", tools.StatuslineRed, "78"), "\x1b[31m5h 78%\x1b[22;39m"},
		{"a later amber", printed(trueColor, tools.StatuslineItems, "five-hours", tools.StatuslineAmber, "79"), "5h 78%"},
		{"terminal", printed(trueColor, tools.StatuslineItems, "model", tools.StatuslineTheme, "terminal"), "\x1b[36mOpus 5.6\x1b[22;39m"},
		{"a theme", printed(trueColor, tools.StatuslineItems, "model", tools.StatuslineTheme, "nord"), "\x1b[38;2;136;192;208mOpus 5.6\x1b[22;39m"},
		{"a theme in 256 colours", printed(Terminal{}, tools.StatuslineItems, "model", tools.StatuslineTheme, "nord"), "\x1b[38;5;110mOpus 5.6\x1b[22;39m"},
		{"own", printed(trueColor, tools.StatuslineItems, "model", tools.StatuslineTheme, "nord", tools.StatuslineColors, "model=#ff0000"), "\x1b[38;2;255;0;0mOpus 5.6\x1b[22;39m"},
		{"a block", printed(trueColor, tools.StatuslineItems, "model", tools.StatuslineTheme, "terminal", tools.StatuslineStyle, "pills"), strings.Join([]string{"", " ", "Opus 5.6", " "}, "\x1b[30m\x1b[46m")},
	} {
		got := test.got
		if test.name == "a block" {
			got = strings.ReplaceAll(got, "\x1b[22;39m\x1b[49m", "")
		}
		if got != test.want {
			t.Errorf("%s: %q, want %q", test.name, got, test.want)
		}
	}
}

func TestANarrowTerminalLosesTheLastItemsFirst(t *testing.T) {
	const items = "model, context, right-edge, cost, duration"
	for width, want := range map[int]string{
		50: "Opus 5.6 │ context 42%" + strings.Repeat(" ", 14) + "$3.20 │ 1h 12m",
		38: "Opus 5.6 │ context 42%  $3.20 │ 1h 12m",
		37: "Opus 5.6 │ context 42%" + strings.Repeat(" ", 10) + "$3.20",
		25: "Opus 5.6 │ context 42%",
		12: "Opus 5.6",
		3:  "Opus 5.6",
	} {
		if got := plain(Preview(settings(tools.StatuslineItems, items), Scene{Command: "(your command)"}, Terminal{Width: width})); got != want {
			t.Errorf("%d columns: %q, want %q", width, got, want)
		}
	}
}

func TestNamesOfOthersCannotSendEscapes(t *testing.T) {
	around := Surroundings{Git: GitFigures{Branch: "a\x1b[2Jb\nc"}}
	if got := Printed(Draw(settings(tools.StatuslineItems, "branch"), Session{}, around, Terminal{})[0]); got != "a [2Jb c" {
		t.Errorf("%q", got)
	}
}

func TestEveryPresetAndThemeDraws(t *testing.T) {
	presets, _ := tools.FindOption(tools.StatuslinePreset)
	for _, preset := range presets.Listed {
		lines := Preview(tools.Switches{}.WithStatuslinePreset(preset.Value), Scene{Command: "(your command)"}, Terminal{Width: 76})
		if len(lines) == 0 || termui.LineWidth(lines[0]) > 76 {
			t.Errorf("%s: %q", preset.Value, plain(lines))
		}
	}
	themes, _ := tools.FindOption(tools.StatuslineTheme)
	if len(themes.Listed) != len(palettes) {
		t.Errorf("%d themes in the list, %d palettes", len(themes.Listed), len(palettes))
	}
	code := regexp.MustCompile(`^\x1b\[[\d;]+m$`)
	for _, theme := range themes.Listed {
		for _, color := range palettes[theme.Value] {
			if got := (colors{true}).code(color, background); color != "" && !code.MatchString(got) {
				t.Errorf("%s: %s is %q", theme.Value, color, got)
			}
		}
	}
}

func repository(t *testing.T) string {
	t.Helper()
	dir := testutil.InitTestRepo(t)
	for _, name := range []string{"staged", "both", "new"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	testutil.Git(t, dir, "add", "staged", "both")
	if err := os.WriteFile(filepath.Join(dir, "both"), []byte("again"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestGitFiguresOfARepository(t *testing.T) {
	dir := repository(t)
	readings := NewReadings(t.TempDir(), settings(tools.StatuslineItems, "branch"))
	starts := 0
	around := func() Surroundings {
		return readings.Around(dir, func(source Source) error {
			starts++
			return readings.Refresh(source, dir)
		})
	}
	want := GitFigures{Branch: "main", Staged: 2, Changed: 1, New: 1}
	if got := around().Git; got != want {
		t.Errorf("%+v, want %+v", got, want)
	}
	if around(); starts != 1 {
		t.Errorf("read %d times within %s", starts, gitKept)
	}
	testutil.Git(t, dir, "checkout", "-q", "--detach")
	if err := readings.Refresh(gitSource, dir); err != nil {
		t.Fatal(err)
	}
	if got := around().Git.Branch; !regexp.MustCompile(`^@[0-9a-f]{7}$`).MatchString(got) {
		t.Errorf("detached at %q", got)
	}
}

func TestParseGitStatus(t *testing.T) {
	got := parseGitStatus("# branch.oid 0123456789\n# branch.head topic\n# branch.ab +3 -1\n1 M. N... a\n2 R. N... b\n1 .M N... c\nu UU N... d\n? e\n")
	if want := (GitFigures{Branch: "topic", Ahead: 3, Behind: 1, Staged: 2, Changed: 1, New: 1, Conflicting: 1}); got != want {
		t.Errorf("%+v, want %+v", got, want)
	}
}

func TestASlowSourceKeepsWhatItSaidBefore(t *testing.T) {
	dir := t.TempDir()
	readings := NewReadings(t.TempDir(), settings(tools.StatuslineItems, "command", tools.StatuslineCommand, "printf '\\033[31mfirst\\033[0m\\nsecond'; exit 0", tools.StatuslineCommandSeconds, "2"))
	if err := readings.Refresh(commandSource, dir); err != nil {
		t.Fatal(err)
	}
	path := readings.path(commandSource, dir)
	old := strings.Replace(read(t, path), time.Now().Format("2006"), "2020", 1)
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	starts := 0
	neverEnds := func(Source) error { starts++; return nil }
	for range 2 {
		started := time.Now()
		if got := readings.Around(dir, neverEnds).Command; got != "first" {
			t.Errorf("%q", got)
		}
		if waited := time.Since(started); waited > 10*waitForReading {
			t.Errorf("waited %s", waited)
		}
	}
	if starts != 1 {
		t.Errorf("started %d times", starts)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestACommandThatFailsSaysNothing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("cmd reads these commands differently")
	}
	t.Setenv("SHELL", "/bin/sh")
	for command, want := range map[string]string{"echo no; exit 3": "", "echo; echo '  yes  '": "yes", "pwd | grep -c .": "1", "sleep 30 & echo early": "early"} {
		if got := CommandText(t.Context(), command, t.TempDir()); got != want {
			t.Errorf("%s: %q, want %q", command, got, want)
		}
	}
}

// lit are the texts of the spans that have a colour, with the colour.
func lit(line termui.Line) map[string]string {
	found := map[string]string{}
	for _, span := range line {
		if span.Attr != "" {
			found[span.Text] = span.Attr
		}
	}
	return found
}

func TestThePreviewPlaysTheAnimation(t *testing.T) {
	still := preview()
	draw := func(motion Motion, frame int, pairs ...string) termui.Line {
		return Preview(settings(pairs...), Scene{Motion: motion, Frame: frame}, Terminal{HasTrueColor: true})[0]
	}
	for _, motion := range []Motion{Sweep, Flash} {
		for frame := range lastFrame + 3 {
			if got := plain([]termui.Line{draw(motion, frame)}); got != still {
				t.Errorf("%s %d: %q", motion, frame, got)
			}
		}
	}
	for frame, want := range map[int]string{0: "4 pending", 2: "▴ pending", 5: "5 pending", lastFrame + 2: "5 pending"} {
		if got := plain([]termui.Line{draw(Tick, frame)}); !strings.Contains(got, want) {
			t.Errorf("tick %d: %q", frame, got)
		}
	}
	if got := lit(draw(Flash, 0, tools.StatuslineBlockedColor, "#0000ff"))[still]; got != "\x1b[38;2;0;0;255m" {
		t.Errorf("a blue flash starts as %q", got)
	}
	// Half way, the light is half its own colour and half that of the text.
	if got := lit(draw(Flash, lastFrame/2, tools.StatuslineBlockedColor, "#0000ff", tools.StatuslineColors, "hunkyard=#00ff00"))[still]; !strings.HasSuffix(got, "\x1b[38;2;0;128;128m") {
		t.Errorf("over green text: %q", got)
	}
	if fast, slow := Frames(settings(tools.StatuslineAnimationSpeed, "fast")), Frames(settings(tools.StatuslineAnimationSpeed, "slow")); fast >= slow {
		t.Errorf("fast has %d frames, slow %d", fast, slow)
	}
}

func TestThePreviewAnimatesAsThePluginDoes(t *testing.T) {
	hooks := filepath.Join("..", "..", "integrations", "claude-code-tools", "hooks")
	animation, player := read(t, filepath.Join(hooks, "animation.ts")), read(t, filepath.Join(hooks, "status-line.ts"))
	wanted := []string{fmt.Sprintf("FRAMES = %d\n", lastFrame+1), fmt.Sprintf("SWEEP_WIDTH = %d\n", sweepWidth), fmt.Sprintf("GREY: Colour = [%v, %v, %v]", unknownShade[0], unknownShade[1], unknownShade[2])}
	for i, name := range tools.ColorNames {
		wanted = append(wanted, fmt.Sprintf("  %s: [%v, %v, %v],\n", name, shades[i][0], shades[i][1], shades[i][2]))
	}
	for _, text := range wanted {
		if !strings.Contains(animation, text) {
			t.Errorf("animation.ts has no %q", text)
		}
	}
	for _, text := range []string{fmt.Sprintf("FRAME_MS = %d\n", FrameTime.Milliseconds()), fmt.Sprintf("{ fast: %d, normal: FRAMES, slow: %d }", framesAt["fast"], framesAt["slow"])} {
		if !strings.Contains(player, text) {
			t.Errorf("status-line.ts has no %q", text)
		}
	}
}

func TestThePreviewHasTheUsageFigures(t *testing.T) {
	draw := func(width int, scene Scene, pairs ...string) string {
		switches := settings(pairs...)
		switches.Claude = map[string]bool{tools.Usage: true}
		return plain(Preview(switches, scene, Terminal{Width: width}))
	}
	for _, test := range []struct {
		got, want string
	}{
		{draw(0, Scene{}, tools.StatuslineItems, "model"), "Opus 5.6  context 42%  5h 78%  week 18%  $3.20"},
		{draw(0, Scene{}, tools.StatuslineItems, "model, context, cost", tools.UsageWeek, "off"), "Opus 5.6 │ context 42% │ $3.20  5h 78%"},
		{draw(24, Scene{}, tools.StatuslineItems, "model"), "Opus 5.6  context 42%"},
		{draw(60, Scene{}, tools.StatuslineItems, "model, right-edge, clock", tools.UsageWeek, "off", tools.UsageCost, "off"), "Opus 5.6" + strings.Repeat(" ", 60-8-5-21) + "00:00  context 42%  5h 78%"},
		{draw(0, Scene{IsAtLimits: true}, tools.StatuslineItems, "model", tools.StatuslineAmber, "60", tools.StatuslineRed, "85"), "Opus 5.6  context 60%  5h 85%  week 18%  $3.20"},
	} {
		if test.got != test.want {
			t.Errorf("got  %q\nwant %q", test.got, test.want)
		}
	}
}

func TestModelAndEffortShowWhatTheSessionHas(t *testing.T) {
	for session, want := range map[string]string{
		`{"model": {"display_name": "Opus 5.6"}, "effort": {"level": "high"}}`: "Opus 5.6 · high",
		`{"model": {"display_name": "Haiku 5.5"}}`:                             "Haiku 5.5",
		`{"effort": {"level": "high"}}`:                                        "high",
	} {
		if got := plain(Draw(settings(tools.StatuslineItems, "model-effort"), ReadSession([]byte(session)), Surroundings{}, Terminal{})); got != want {
			t.Errorf("%s: %q", session, got)
		}
	}
}

func TestModelAndEffortTogetherKeepTheColorOfTheModel(t *testing.T) {
	for colors, want := range map[string]string{
		"model=cyan, effort=red":        "\x1b[36m",
		"model-effort=green, model=red": "\x1b[32m",
		"effort=red":                    "",
	} {
		line := Preview(settings(tools.StatuslineItems, "model-effort", tools.StatuslineColors, colors), Scene{}, Terminal{})[0]
		if got := lit(line)["Opus 5.6 · high"]; got != want {
			t.Errorf("%s: %q", colors, got)
		}
	}
}
