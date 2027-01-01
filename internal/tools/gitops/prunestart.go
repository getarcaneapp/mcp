// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package gitops

import (
	"context"
	"fmt"
	"net/http"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// Turning autoSync on from off runs the sync at once (UpdateSync's kickSync,
// gitops/service.go at Arcane v3.6.0). On a discovery sync that already has
// discoverPrune on, that is the run gitops.sync asks about, and the arguments
// do not show it, so such a call asks first (D10).

// pruneStartSays and pruneStartNote are the served texts of the check. The
// note follows what was found, or that it could not be told.
const (
	pruneStartSays = "the sync has discoverPrune on and autoSync off, or this server cannot tell"
	pruneStartNote = "Turning autoSync on runs the sync at once, and a run with discoverPrune on deletes the project, with its containers and files, or the Swarm stack, of each stack whose compose file is gone from its directory, a moved directory included. Volumes stay."
)

// syncDetails is the part of Arcane's answer about a sync the check reads.
type syncDetails struct {
	Data struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		AutoSync      bool   `json:"autoSync"`
		DiscoverPrune bool   `json:"discoverPrune"`
	} `json:"data"`
}

// startsPruning is the ConfirmCheck of gitops.update: it reports a call with
// autoSync true that starts a pruning run. A call that turns discoverPrune
// off too reads nothing, since the run it starts does not prune. An Arcane
// older than v3.6.0 has no such sync, and its answer lacks the field.
func startsPruning(ctx context.Context, deps *toolutil.Deps, spec *toolutil.ActionSpec, args map[string]any) (toolutil.Finding, error) {
	if args["discoverPrune"] == false {
		return toolutil.Finding{}, nil
	}
	req, err := toolutil.BuildRequest(deps, spec, args)
	if err != nil {
		return toolutil.Finding{}, nil //nolint:nilerr // the call fails the same way in BuildRequest, with nothing sent, so this is no failed read
	}
	// The sync has the path of the action, with GET.
	var s syncDetails
	if err = deps.Client.JSON(ctx, arcane.Request{Path: req.Path}, &s); err != nil {
		switch arcane.StatusOf(err) {
		case http.StatusNotFound:
			// Nothing to run, and Arcane's own 404 says so.
			return toolutil.Finding{}, err
		case http.StatusForbidden:
			return cannotTell("reading it needs gitops:read (" + toolutil.ReadFailure(err) + ")"), err
		}
		return cannotTell("reading it failed (" + toolutil.ReadFailure(err) + ")"), err
	}
	switch {
	case s.Data.ID == "":
		return cannotTell("Arcane's answer was incomplete"), nil
	case s.Data.AutoSync, !s.Data.DiscoverPrune:
		return toolutil.Finding{}, nil
	}
	return toolutil.Finding{Text: fmt.Sprintf("The discovery sync %s has discoverPrune on and autoSync off.", toolutil.QuoteValue(s.Data.Name))}, nil
}

// cannotTell is the finding of a check that could not read the sync, and why.
func cannotTell(why string) toolutil.Finding {
	return toolutil.Finding{
		Text:   "This server could not tell whether the sync has discoverPrune on and autoSync off: " + why + ".",
		Unsure: true,
	}
}
