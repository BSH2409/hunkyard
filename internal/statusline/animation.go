package statusline

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
)

// The plugin animates the real line in
// integrations/claude-code-tools/hooks/animation.ts and status-line.ts. The preview
// draws the same frames here; a test compares the numbers of both.

// Motion is what Hunkyard's text does when something happened.
type Motion string

const (
	Sweep Motion = "sweep"
	Tick  Motion = "tick"
	Flash Motion = "flash"
)

const (
	FrameTime  = 100 * time.Millisecond
	lastFrame  = 8
	sweepWidth = 14
)

var framesAt = map[string]int{"fast": 5, "normal": lastFrame + 1, "slow": 18}

var lightOptions = map[Motion]string{Sweep: tools.StatuslineRulesColor, Tick: tools.StatuslineCorrectionColor, Flash: tools.StatuslineBlockedColor}

type rgb [3]float64

// shades are in the order of tools.ColorNames.
var shades = []rgb{{255, 90, 90}, {90, 220, 120}, {255, 200, 60}, {90, 150, 255}, {230, 110, 230}, {90, 235, 255}, {235, 235, 235}}

var unknownShade = rgb{168, 168, 168}

func shadeOf(color string) rgb {
	if at := slices.Index(tools.ColorNames, color); at >= 0 {
		return shades[at]
	}
	value, err := strconv.ParseUint(strings.TrimPrefix(color, "#"), 16, 24)
	if err != nil || !strings.HasPrefix(color, "#") {
		return unknownShade
	}
	return rgb{float64(value >> 16), float64(value >> 8 & 0xff), float64(value & 0xff)}
}

// Frames is how many frames a motion has at the speed the user chose.
func Frames(settings tools.Switches) int {
	return framesAt[settings.Option(tools.StatuslineAnimationSpeed)]
}

var pendingNumber = regexp.MustCompile(`\d+( pending)`)

// animated is text in the frame of motion, which starts from ink.
func animated(text string, motion Motion, frame int, settings tools.Switches, ink string, terminal Terminal) termui.Line {
	frames := Frames(settings)
	at := float64(min(frame, frames-1)) * lastFrame / float64(frames-1)
	from, to := shadeOf(ink), shadeOf(settings.Option(lightOptions[motion]))
	lit := func(text string, share float64) termui.Span {
		if share <= 0 || frame >= frames {
			return termui.Span{Text: text}
		}
		mixed := func(i int) int { return int(math.Round(from[i] + (to[i]-from[i])*share)) }
		return termui.Span{Text: text, Attr: ColorCode(fmt.Sprintf("#%02x%02x%02x", mixed(0), mixed(1), mixed(2)), terminal)}
	}
	switch motion {
	case Sweep:
		letters := []rune(text)
		centre := at/lastFrame*float64(len(letters)+2*sweepWidth) - sweepWidth
		var line termui.Line
		for i, letter := range letters {
			line = append(line, lit(string(letter), 1-math.Abs(float64(i)-centre)/sweepWidth))
		}
		return line
	case Flash:
		return termui.Line{lit(text, 1-at/lastFrame)}
	case Tick:
		place := pendingNumber.FindStringSubmatchIndex(text)
		if place == nil {
			break
		}
		before, number, after := text[:place[0]], text[place[0]:place[2]], text[place[2]:]
		switch count, _ := strconv.Atoi(number); {
		case at >= 2 && at < 4:
			number = strings.Repeat(" ", len(number)-1) + "▴"
		case at >= 4:
			number = strconv.Itoa(count + 1)
		}
		share := 1.0
		if at >= 5 {
			share = 1 - (at-4)/5
		}
		return termui.Line{{Text: before}, lit(number, share), {Text: after}}
	}
	return termui.Plain(text)
}
