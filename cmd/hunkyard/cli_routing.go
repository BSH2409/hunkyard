package main

import (
	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/focus"
	"github.com/BSH2409/hunkyard/internal/live"
	"github.com/BSH2409/hunkyard/internal/localonly"
	"github.com/BSH2409/hunkyard/internal/preview"
	"github.com/BSH2409/hunkyard/internal/session"
)

type positionalRoute int

const (
	positionalRouteReview positionalRoute = iota
	positionalRouteChangeReview
	positionalRouteLive
	positionalRoutePreview
)

var (
	runReviewForPositionalCLI  = session.RunReview
	runLiveForPositionalCLI    = live.RunLive
	runPreviewForPositionalCLI = preview.RunPreview
)

func routePositionalArgs(args []string) positionalRoute {
	if localonly.Enabled() {
		return localPositionalRoute(args)
	}
	if _, ok := changeReviewArgs(args); ok {
		return positionalRouteChangeReview
	}
	if live.LooksLikeLiveArgs(args) {
		return positionalRouteLive
	}
	if preview.LooksLikePreviewArgs(args) {
		return positionalRoutePreview
	}
	return positionalRouteReview
}

func localPositionalRoute(args []string) positionalRoute {
	if live.LooksLikeLiveArgs(args) && localonly.CheckURL(args[0]) == nil {
		return positionalRouteLive
	}
	if preview.LooksLikePreviewArgs(args) {
		return positionalRoutePreview
	}
	return positionalRouteReview
}

func changeReviewArgs(args []string) ([]string, bool) {
	if len(args) != 1 {
		return nil, false
	}
	if !focus.LooksLikePRURL(args[0]) {
		return nil, false
	}
	return []string{"--pr", args[0]}, true
}

func runPositionalCLI(args []string) {
	route := routePositionalArgs(args)
	startCommandTelemetry(positionalTelemetryName(route), args)
	switch route {
	case positionalRouteChangeReview:
		changeArgs, _ := changeReviewArgs(args)
		clicmd.Exit(runReviewForPositionalCLI(changeArgs))
	case positionalRouteLive:
		runLiveForPositionalCLI(args)
	case positionalRoutePreview:
		runPreviewForPositionalCLI(args)
	default:
		clicmd.Exit(runReviewForPositionalCLI(args))
	}
}

func positionalTelemetryName(route positionalRoute) string {
	switch route {
	case positionalRouteLive:
		return "live"
	case positionalRoutePreview:
		return "preview"
	default:
		return "review"
	}
}
