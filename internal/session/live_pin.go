package session

import (
	"encoding/json"
	"os"
	"slices"
	"time"
)

type PinScreenshot struct {
	File        string      `json:"file"`
	Width       int         `json:"width"`
	Height      int         `json:"height"`
	Scale       float64     `json:"scale"`
	BandOffsetY int         `json:"band_offset_y"`
	MarkerRect  PinRect     `json:"marker_rect"`
	Viewport    PinViewport `json:"viewport"`
}

type PinRect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

type PinViewport struct {
	Width   int `json:"width"`
	Height  int `json:"height"`
	ScrollX int `json:"scroll_x"`
	ScrollY int `json:"scroll_y"`
}

type LiveArea struct {
	Bounds    PinRect       `json:"bounds"`
	ScrollX   int           `json:"scroll_x"`
	ScrollY   int           `json:"scroll_y"`
	Container *AreaScroller `json:"scroll_container,omitempty"`
}

type AreaScroller struct {
	Selector string `json:"selector"`
	ScrollX  int    `json:"scroll_x"`
	ScrollY  int    `json:"scroll_y"`
}

type PinShot struct {
	Screenshot *PinScreenshot `json:"pin_screenshot,omitempty"`
	Status     string         `json:"screenshot_status,omitempty"`
	Reason     string         `json:"screenshot_reason,omitempty"`
}

type PinTarget struct {
	ID        string    `json:"id"`
	DOMAnchor DOMAnchor `json:"dom_anchor"`
	PinShot
}

type PinCapture struct {
	ID        string         `json:"id"`
	TargetID  string         `json:"target_id,omitempty"`
	Round     int            `json:"round"`
	DOMAnchor DOMAnchor      `json:"dom_anchor"`
	Original  *PinScreenshot `json:"original"`
	Current   *PinScreenshot `json:"current"`
}

func (s *Session) RetainPinCapture(path, id, targetID, originalFile string, round int, expectedAnchor *DOMAnchor, shot PinScreenshot) (PinCapture, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	file, index := s.locateFileCommentLocked(path, id)
	if file == nil || round != s.ReviewRound {
		return PinCapture{}, false, false
	}
	pin := &file.Comments[index]
	for _, retained := range pin.PinCaptures {
		if retained.TargetID == targetID && retained.Round == round {
			return retained, false, true
		}
	}
	anchor, original := pin.DOMAnchor, pin.PinScreenshot
	if targetID != "" {
		anchor, original = nil, nil
		for _, target := range pin.AdditionalTargets {
			if target.ID == targetID {
				anchor, original = &target.DOMAnchor, target.Screenshot
				break
			}
		}
	}
	if !SamePinTarget(anchor, expectedAnchor) || original == nil || original.File != originalFile ||
		shot.Viewport.Width != original.Viewport.Width || shot.Viewport.Height != original.Viewport.Height {
		return PinCapture{}, false, false
	}
	capture := PinCapture{
		ID: randomID("capture_"), TargetID: targetID, Round: round,
		DOMAnchor: *anchor, Original: original, Current: &shot,
	}
	pin.PinCaptures = append(slices.Clone(pin.PinCaptures), capture)
	s.scheduleWrite()
	return capture, true, true
}

func (c Comment) PinShots() []*PinScreenshot {
	shots := make([]*PinScreenshot, 0, 1+len(c.AdditionalTargets))
	if c.PinScreenshot != nil {
		shots = append(shots, c.PinScreenshot)
	}
	for _, target := range c.AdditionalTargets {
		if target.Screenshot != nil {
			shots = append(shots, target.Screenshot)
		}
	}
	for _, capture := range c.PinCaptures {
		for _, shot := range []*PinScreenshot{capture.Original, capture.Current} {
			if shot != nil {
				shots = append(shots, shot)
			}
		}
	}
	return shots
}

func SamePinTarget(a, b *DOMAnchor) bool {
	return a != nil && b != nil && a.Area == nil && b.Area == nil && a.Pathname == b.Pathname && a.RouteVariant == b.RouteVariant &&
		a.CSSSelector == b.CSSSelector && slices.Equal(a.TagChain, b.TagChain)
}

func (s *Session) PlaceLivePin(filePath, body, author string, anchor *DOMAnchor, shot PinShot) (c Comment, merged, ok bool) {
	s.mu.RLock()
	existingID := ""
	if fe := s.fileByPathLocked(filePath); fe != nil {
		for _, existing := range fe.Comments {
			if !existing.Resolved && len(existing.AdditionalTargets) == 0 && SamePinTarget(existing.DOMAnchor, anchor) {
				existingID = existing.ID
				break
			}
		}
	}
	s.mu.RUnlock()
	if existingID != "" {
		if _, ok := s.AddReply(filePath, existingID, body, author); !ok {
			return Comment{}, false, false
		}
		s.mu.RLock()
		defer s.mu.RUnlock()
		f, i := s.locateFileCommentLocked(filePath, existingID)
		if f == nil {
			return Comment{}, false, false
		}
		return f.Comments[i], true, true
	}
	c, ok = s.StartLivePinThread(filePath, author, Comment{Body: body, DOMAnchor: anchor,
		PinScreenshot: shot.Screenshot, ScreenshotStatus: shot.Status, ScreenshotReason: shot.Reason})
	return c, false, ok
}

func (s *Session) StartLivePinThread(filePath, author string, c Comment) (Comment, bool) {
	c.AdditionalTargets = slices.Clone(c.AdditionalTargets)
	for i := range c.AdditionalTargets {
		c.AdditionalTargets[i].ID = randomID("t_")
	}
	c.RelatedThreadIDs = slices.Clone(c.RelatedThreadIDs)
	c.RecordedSteps = slices.Clone(c.RecordedSteps)
	c.StepRecordings = slices.Clone(c.StepRecordings)
	for i, steps := range c.StepRecordings {
		c.StepRecordings[i] = slices.Clone(steps)
	}
	return s.addLivePin(filePath, author, c)
}

func MatchPinTargetIDs(targets []PinTarget, ids []string) bool {
	if len(targets) != len(ids) {
		return false
	}
	for i, target := range targets {
		if target.ID != ids[i] {
			return false
		}
	}
	return true
}

func PinTargetAnchorsMatch(targets []PinTarget, anchors []DOMAnchor) bool {
	if len(targets) != len(anchors) {
		return false
	}
	for i, target := range targets {
		if !SamePinTarget(&target.DOMAnchor, &anchors[i]) {
			return false
		}
	}
	return true
}

func (s *Session) UpdatePinTargets(filePath, id string, primary *DOMAnchor, expectedIDs []string, expectedAnchors []DOMAnchor, targets []PinTarget) (Comment, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	file, index := s.locateFileCommentLocked(filePath, id)
	if file == nil {
		return Comment{}, false
	}
	comment := &file.Comments[index]
	if !SamePinTarget(comment.DOMAnchor, primary) || !MatchPinTargetIDs(comment.AdditionalTargets, expectedIDs) {
		return Comment{}, false
	}
	if expectedAnchors != nil && !PinTargetAnchorsMatch(comment.AdditionalTargets, expectedAnchors) {
		return Comment{}, false
	}
	targets = slices.Clone(targets)
	for i := range targets {
		if targets[i].ID == "" {
			targets[i].ID = randomID("t_")
		}
	}
	comment.AdditionalTargets = targets
	comment.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	s.scheduleWrite()
	return *comment, true
}

func removePinScreenshots(reviewPath string) {
	paths := ReviewPathsFor(reviewPath)
	data, err := os.ReadFile(paths.Review)
	if err != nil {
		return
	}
	var review struct {
		Files map[string]struct {
			Comments []Comment `json:"comments"`
		} `json:"files"`
	}
	if json.Unmarshal(data, &review) != nil {
		return
	}
	for _, f := range review.Files {
		for _, c := range f.Comments {
			for _, shot := range c.PinShots() {
				if path, _, err := attachmentPathFor(reviewPath, shot.File); err == nil {
					_ = os.Remove(path)
				}
			}
		}
	}
}

// "unchecked" is not stored: a pin is unchecked when PinCheckedRound is
// behind the review round.
const (
	PinCurrent  = "current"
	PinOutdated = "outdated"
)

type PinFingerprint struct {
	Text          string `json:"text"`
	Prefix        string `json:"prefix"`
	Suffix        string `json:"suffix"`
	Width         int    `json:"width"`
	Height        int    `json:"height"`
	ViewportWidth int    `json:"viewport_width"`
	HTMLHash      string `json:"html_hash"`
}

func (s *Session) ReplacePinShot(filePath, id string, shot PinShot) *PinScreenshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	fe, i := s.locateFileCommentLocked(filePath, id)
	if fe == nil || fe.Comments[i].DOMAnchor == nil {
		return nil
	}
	c := &fe.Comments[i]
	old := c.PinScreenshot
	c.PinScreenshot = shot.Screenshot
	c.ScreenshotStatus = shot.Status
	c.ScreenshotReason = shot.Reason
	s.scheduleWrite()
	return old
}
