// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package upload

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/arcane"
	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// The upload kinds Arcane downloads: project-archive since v3.4.0, and since
// v3.5.1 volume-backup for a session volume.export made, which its answer
// tells by naming the volume it was taken from (source).
const (
	projectArchiveKind = "project-archive"
	volumeBackupKind   = "volume-backup"
)

// uploadSession is what the size check reads of a session.
type uploadSession struct {
	Source string `json:"source"`
	Size   int64  `json:"size"`
}

// sessionDownload is upload.session_download: it reads the session's size
// first and refuses a file over ARCANE_MCP_MAX_DOWNLOAD_BYTES before asking
// for it. Arcane deletes the session once it has read the whole file into
// the connection (upload/service.go DownloadSession at v3.5.1), whatever the
// client keeps, so a small file over the cap would be lost undelivered. A
// session Arcane does not download goes there unchecked, since its 403 is
// the answer and a size refusal would only hide it: another kind, and a
// volume-backup one without source (sent with upload.session_create, or any
// on an Arcane older than v3.5.1).
func sessionDownload(ctx context.Context, deps *toolutil.Deps, spec *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
	req, err := toolutil.BuildRequest(deps, spec, args)
	if err != nil {
		return nil, err
	}
	if kind, _ := args["kind"].(string); kind == projectArchiveKind || kind == volumeBackupKind {
		// The session is the download's path without its last segment.
		session, readErr := readSession(ctx, deps, strings.TrimSuffix(req.Path, "/download"))
		if readErr != nil {
			return nil, readErr
		}
		if kind == projectArchiveKind || session.Source != "" {
			if sizeErr := overDownloadLimit(deps, session.Size); sizeErr != nil {
				return nil, sizeErr
			}
		}
	}
	res, err := toolutil.ExecuteREST(ctx, deps, spec, args)
	if err != nil {
		return nil, err
	}
	if res.Data["truncated"] == true {
		return nil, errUncheckedCut(downloadLimit(deps))
	}
	return res, nil
}

// errUncheckedCut is the error of a download cut at limit, which only one whose
// size was not checked can be. Arcane may have deleted the session by then
// (see sessionDownload), so a larger limit alone does not bring the file.
func errUncheckedCut(limit int64) error {
	return fmt.Errorf("the session's file is over ARCANE_MCP_MAX_DOWNLOAD_BYTES (%d), so it is not returned, and this credential may not read the session (projects:create, or volumes:upload for a volume export), so its size was not checked first. "+
		"Arcane deletes a session once it has sent the whole file, which may have happened: raise the limit and call again, and if that answers 404, make the export again with project.export or volume.export", limit)
}

// readSession reads the upload session at path. It is the zero session, and
// no error, when the caller may not read it: that needs projects:create or
// volumes:upload, the download only projects:export or volumes:backup, so a
// caller with only the latter downloads unchecked, as the usage says, and
// gets errUncheckedCut for a file over the limit.
func readSession(ctx context.Context, deps *toolutil.Deps, path string) (uploadSession, error) {
	var answer struct {
		Data uploadSession `json:"data"`
	}
	err := deps.Client.JSON(ctx, arcane.Request{Method: http.MethodGet, Path: path}, &answer)
	if apiErr, ok := errors.AsType[*arcane.APIError](err); ok && apiErr.Status == http.StatusForbidden {
		return uploadSession{}, nil
	}
	return answer.Data, err
}

// downloadLimit is how many bytes of a file one call returns.
func downloadLimit(deps *toolutil.Deps) int64 {
	if deps.MaxDownloadBytes <= 0 {
		return toolutil.DefaultMaxDownloadBytes
	}
	return deps.MaxDownloadBytes
}

// overDownloadLimit is the refusal of a file of size bytes over the download
// limit, nil when it fits.
func overDownloadLimit(deps *toolutil.Deps, size int64) error {
	limit := downloadLimit(deps)
	if size <= limit {
		return nil
	}
	return fmt.Errorf("the session's file is %d bytes, over ARCANE_MCP_MAX_DOWNLOAD_BYTES (%d), so nothing was downloaded and the session stays: raise the limit, or copy the file chunk by chunk with upload.chunk_get, which needs a limit of at least the session's chunkSize", size, limit)
}
