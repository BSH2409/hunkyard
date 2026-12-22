package server

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/session"
)

func isValidPinRouteVariant(variant string) bool {
	if variant == "" {
		return true
	}
	if len(variant) > 4096 || (variant[0] != '?' && variant[0] != '#') {
		return false
	}
	_, err := url.Parse(variant)
	return err == nil
}

// validatePinScreenshot accepts a screenshot that is a PNG attachment of this
// review, or a failed capture with a short reason.
func (s *Server) validatePinScreenshot(shot *session.PinScreenshot, status, reason string) error {
	if status != "" && status != "failed" {
		return errors.New("screenshot_status must be empty or \"failed\"")
	}
	if len(reason) > 200 {
		return errors.New("screenshot_reason too long")
	}
	if shot == nil {
		return nil
	}
	path, mime, err := session.AttachmentPathFor(s.reviewPath, shot.File)
	if err != nil || mime != "image/png" {
		return errors.New("pin_screenshot.file must be a PNG attachment of this review")
	}
	if _, err := os.Stat(path); err != nil {
		return errors.New("pin_screenshot.file must be a PNG attachment of this review")
	}
	return nil
}

// removePinAttachments deletes the screenshots of a deleted pin that can no
// longer be restored.
func (s *Server) removePinAttachments(deleted session.Comment) {
	for _, shot := range deleted.PinShots() {
		s.removeAttachment(shot.File)
	}
}

// removeAttachment deletes a pin screenshot that was replaced or whose pin
// was deleted, unless a published batch still points the agent at it (or the
// publications cannot be read); review cleanup removes those.
func (s *Server) removeAttachment(filename string) {
	if store, err := s.feedbackStore(); err != nil {
		return
	} else if published, err := store.ReferencesAttachment(filename); err != nil || published {
		return
	}
	for _, comments := range s.session.Load().GetVisibleComments() {
		for _, comment := range comments {
			for _, shot := range comment.PinShots() {
				if shot.File == filename {
					return
				}
			}
		}
	}
	if path, _, err := session.AttachmentPathFor(s.reviewPath, filename); err == nil {
		_ = os.Remove(path)
	}
}

func (s *Server) validatePinPatch(req fileCommentPatch, newShot bool) error {
	if req.DOMAnchor != nil && req.DOMAnchor.Area != nil {
		return errors.New("draw a new area to change an area selection")
	}
	if req.DOMAnchor != nil && !isValidPinRouteVariant(req.DOMAnchor.RouteVariant) {
		return errors.New("invalid pin route variant")
	}
	if !newShot {
		return nil
	}
	if req.DOMAnchor == nil {
		return errors.New("a pin screenshot comes only with a new dom_anchor")
	}
	return s.validatePinScreenshot(req.Screenshot, req.Status, req.Reason)
}

func isValidPinPathname(path string) bool {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "?#\\") {
		return false
	}
	_, err := url.ParseRequestURI(path)
	return err == nil
}

func (s *Server) validateAdditionalPinTargets(path string, primary *session.DOMAnchor, targets []session.PinTarget) error {
	if primary == nil || primary.Area != nil || primary.Pathname != path || !isValidPinPathname(path) || strings.TrimSpace(primary.CSSSelector) == "" {
		return errors.New("additional targets require a primary pin on this page")
	}
	if len(targets) > 7 {
		return errors.New("a pin can have at most eight targets")
	}
	anchors := []*session.DOMAnchor{primary}
	for _, target := range targets {
		anchor := &target.DOMAnchor
		if anchor.Area != nil || !isValidPinPathname(anchor.Pathname) || !isValidPinRouteVariant(anchor.RouteVariant) || strings.TrimSpace(anchor.CSSSelector) == "" {
			return errors.New("additional targets require a page path and an element selector")
		}
		for _, previous := range anchors {
			if session.SamePinTarget(previous, anchor) {
				return errors.New("pin targets must identify different elements")
			}
		}
		if err := s.validatePinScreenshot(target.Screenshot, target.Status, target.Reason); err != nil {
			return err
		}
		anchors = append(anchors, anchor)
	}
	return nil
}

func validAreaAnchor(path string, anchor *session.DOMAnchor) bool {
	if anchor.Pathname != path || !isValidPinPathname(path) || anchor.CSSSelector != "" || len(anchor.TagChain) != 0 {
		return false
	}
	rect := anchor.Area.Bounds
	return rect.X >= 0 && rect.Y >= 0 && rect.Width > 0 && rect.Height > 0 &&
		rect.Width <= anchor.ViewportWidth && rect.Height <= anchor.ViewportHeight &&
		rect.X <= anchor.ViewportWidth-rect.Width && rect.Y <= anchor.ViewportHeight-rect.Height
}

func boundedPinText(text string) string {
	text = strings.TrimSpace(text)
	runes := 0
	for offset := range text {
		if runes == 160 {
			return text[:offset]
		}
		runes++
	}
	return text
}

func pinBreadcrumb(pin *feedback.PinContext, tags []string) string {
	var parts []string
	if pin.Landmark != "" {
		parts = append(parts, pin.Landmark)
	}
	target := pin.Role
	if target == "" && len(tags) > 0 {
		target = strings.ToLower(boundedPinText(tags[len(tags)-1]))
	}
	if pin.AccessibleName != "" {
		target = strings.TrimSpace(target + " “" + pin.AccessibleName + "”")
	}
	if target != "" {
		parts = append(parts, target)
	}
	if pin.ShadowTargetLabel != "" {
		parts = append(parts, pin.ShadowTargetLabel)
	}
	return strings.Join(parts, " › ")
}

func (s *Server) pinContext(c session.Comment, round int, sources *componentSources) *feedback.PinContext {
	anchor := c.DOMAnchor
	pin := &feedback.PinContext{
		Route:             anchor.Pathname,
		RouteVariant:      anchor.RouteVariant,
		Selector:          anchor.CSSSelector,
		AccessibleName:    boundedPinText(anchor.AccessibleName),
		Role:              boundedPinText(anchor.Role),
		Landmark:          boundedPinText(anchor.Landmark),
		ShadowTargetLabel: boundedPinText(anchor.ShadowTargetLabel),
		Status:            c.PinStatus,
		ScreenshotStatus:  c.ScreenshotStatus,
		ScreenshotReason:  c.ScreenshotReason,
		Marker:            feedback.PinMarker,
	}
	if c.PinStatus == "" || c.PinCheckedRound < round {
		pin.Status = "unchecked"
	}
	if area := anchor.Area; area != nil {
		pin.Area = &feedback.PinArea{Bounds: feedback.Rect(area.Bounds), ScrollX: area.ScrollX, ScrollY: area.ScrollY}
		if area.Container != nil {
			container := feedback.PinAreaScroller(*area.Container)
			pin.Area.Container = &container
		}
	} else {
		pin.Breadcrumb = pinBreadcrumb(pin, anchor.TagChain)
		pin.ComponentSource = sources.resolve(anchor.ComponentKey)
	}
	if anchor.ViewportWidth > 0 && anchor.ViewportHeight > 0 {
		pin.Viewport.Width, pin.Viewport.Height = anchor.ViewportWidth, anchor.ViewportHeight
	}
	if shot := c.PinScreenshot; shot != nil {
		pin.Screenshot = &feedback.PinShot{
			URL:         fmt.Sprintf("http://localhost:%d/api/attachments/%s", s.port, shot.File),
			Width:       shot.Width,
			Height:      shot.Height,
			Scale:       shot.Scale,
			BandOffsetY: shot.BandOffsetY,
		}
		pin.MarkerRect = feedback.Rect(shot.MarkerRect)
		if pin.Viewport.Width > 0 && (pin.Viewport.Width != shot.Viewport.Width || pin.Viewport.Height != shot.Viewport.Height) {
			pin.SelectionViewport = &feedback.ViewportSize{Width: pin.Viewport.Width, Height: pin.Viewport.Height}
		}
		pin.Viewport = feedback.Viewport(shot.Viewport)
	}
	for _, target := range c.AdditionalTargets {
		context := s.pinContext(session.Comment{
			DOMAnchor: &target.DOMAnchor, PinScreenshot: target.Screenshot,
			ScreenshotStatus: target.Status, ScreenshotReason: target.Reason,
		}, round, sources)
		pin.AdditionalTargets = append(pin.AdditionalTargets, feedback.PinTargetContext{ID: target.ID, PinContext: *context})
	}
	for _, capture := range c.PinCaptures {
		if capture.Original == nil || capture.Current == nil {
			continue
		}
		pin.Captures = append(pin.Captures, feedback.PinCaptureContext{
			ID: capture.ID, TargetID: capture.TargetID, Round: capture.Round,
			Route: capture.DOMAnchor.Pathname, RouteVariant: capture.DOMAnchor.RouteVariant, Selector: capture.DOMAnchor.CSSSelector,
			URL:         fmt.Sprintf("http://localhost:%d/live#pin=%s&capture=%s", s.port, url.QueryEscape(c.ID), url.QueryEscape(capture.ID)),
			OriginalURL: fmt.Sprintf("http://localhost:%d/api/attachments/%s", s.port, capture.Original.File),
			CurrentURL:  fmt.Sprintf("http://localhost:%d/api/attachments/%s", s.port, capture.Current.File),
		})
	}
	return pin
}
