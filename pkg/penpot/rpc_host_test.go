package penpot_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/penpot"
)

// rpcHost implements the port over Penpot's RPC API, for the tests only: the hub has no Penpot client (ADR 0001,
// point 2) and the production one is DEN-1104. rpc_file_test.go reads the files it gets.
type rpcHost struct {
	backend, exporter string // addresses without a path
	token             string
	client            *http.Client
	wasm              bool // export with the exporter's renderer without a browser
}

// anonymousID is the id of the profile that Penpot gives a caller it does not know.
const anonymousID = "00000000-0000-0000-0000-000000000000"

// post sends a body and returns the status and the answer.
func (h rpcHost) post(ctx context.Context, url, mime string, body []byte, credentials ...string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", mime)
	req.Header.Set("Accept", mime)
	for i := 0; i+1 < len(credentials); i += 2 {
		req.Header.Set(credentials[i], credentials[i+1])
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, err
}

// command runs one RPC command with the access token and decodes its answer.
func (h rpcHost) command(ctx context.Context, name string, params, out any) error {
	return h.commandAs(ctx, name, params, out, "Authorization", "Token "+h.token)
}

func (h rpcHost) commandAs(ctx context.Context, name string, params, out any, credentials ...string) error {
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	status, raw, err := h.post(ctx, h.backend+"/api/rpc/command/"+name, "application/json", body, credentials...)
	if err != nil {
		return err
	}
	var failure struct{ Code, Hint string }
	if status >= http.StatusBadRequest {
		_ = json.Unmarshal(raw, &failure) // without a readable reason the status has to do
	}
	switch {
	case status == http.StatusUnauthorized:
		return fmt.Errorf("%w: penpot refused the access token (HTTP 401 %s)", penpot.ErrNotConfigured, failure.Code)
	case status == http.StatusNotFound:
		return fmt.Errorf("%w: %s", penpot.ErrNotFound, body)
	case status >= http.StatusBadRequest:
		return fmt.Errorf("%s: HTTP %d %s %s", name, status, failure.Code, failure.Hint)
	case len(raw) == 0:
		return nil
	}
	return json.Unmarshal(raw, out)
}

type named struct{ ID, Name string }

// projects calls visit for each project of each team that the account is in.
func (h rpcHost) projects(ctx context.Context, visit func(team, project named) error) error {
	var teams []named
	if err := h.command(ctx, "get-teams", struct{}{}, &teams); err != nil {
		return err
	}
	for _, team := range teams {
		var projects []named
		if err := h.command(ctx, "get-projects", map[string]string{"teamId": team.ID}, &projects); err != nil {
			return err
		}
		for _, project := range projects {
			if err := visit(team, project); err != nil {
				return err
			}
		}
	}
	return nil
}

func (h rpcHost) Files(ctx context.Context) ([]penpot.File, error) {
	var out []penpot.File
	err := h.projects(ctx, func(team, project named) error {
		var files []struct {
			ID, Name string
			Revn     int
		}
		err := h.command(ctx, "get-project-files", map[string]string{"projectId": project.ID}, &files)
		for _, f := range files {
			out = append(out, penpot.File{ID: f.ID, Name: f.Name, Revision: f.Revn, Project: project.Name, Team: team.Name})
		}
		return err
	})
	return out, err
}

func (h rpcHost) file(ctx context.Context, id string) (rpcFile, error) {
	var f rpcFile
	return f, h.command(ctx, "get-file", map[string]string{"id": id}, &f)
}

func (h rpcHost) Pages(ctx context.Context, fileID string) ([]penpot.Page, error) {
	f, err := h.file(ctx, fileID)
	return f.pages(), err
}

func (h rpcHost) Tokens(ctx context.Context, fileID string) ([]penpot.Token, error) {
	f, err := h.file(ctx, fileID)
	if err != nil {
		return nil, err
	}
	return f.tokens()
}

func (h rpcHost) Components(ctx context.Context, fileID string) ([]penpot.Component, error) {
	f, err := h.file(ctx, fileID)
	return f.components(), err
}

func (h rpcHost) Frames(ctx context.Context, fileID, pageID string) ([]penpot.Frame, error) {
	f, err := h.file(ctx, fileID)
	return f.frames(pageID), err
}

func (h rpcHost) Frame(ctx context.Context, link penpot.Link) (penpot.Frame, error) {
	f, err := h.file(ctx, link.FileID)
	if err != nil {
		return penpot.Frame{}, err
	}
	return f.frame(link)
}

// anonymous reports whether Penpot takes a caller with these credentials for nobody.
func (h rpcHost) anonymous(ctx context.Context, credentials ...string) (bool, error) {
	var profile named
	err := h.commandAs(ctx, "get-profile", struct{}{}, &profile, credentials...)
	return profile.ID == anonymousID, err
}

// ExportSVG asks Penpot's exporter, which knows its caller by the session cookie only and reads the design with
// it. The access token goes there because the exporter takes nothing else.
func (h rpcHost) ExportSVG(ctx context.Context, link penpot.Link) (string, error) {
	body := fmt.Sprintf(`["^ ","~:cmd","~:export-shapes","~:wait",true,"~:is-wasm",%t,"~:profile-id","~u%s","~:exports",[["^ ",`+
		`"~:file-id","~u%s","~:page-id","~u%s","~:object-id","~u%s","~:type","~:svg","~:suffix","","~:scale",1,"~:name","frame"]]]`,
		h.wasm, anonymousID, link.FileID, link.PageID, link.FrameID)
	cookie := []string{"Cookie", "auth-token=" + h.token}
	status, raw, err := h.post(ctx, h.exporter+"/api/export", "application/transit+json", []byte(body), cookie...)
	if err != nil {
		return "", err
	}
	if status == http.StatusOK {
		return "", fmt.Errorf("the exporter now accepts an access token: read and check the SVG it made")
	}
	if nobody, err := h.anonymous(ctx, cookie...); err != nil || !nobody {
		return "", fmt.Errorf("the exporter failed for another reason than the session: HTTP %d %s (%w)", status, raw, err)
	}
	reason, _, _ := strings.Cut(string(raw), `\n`)
	return "", fmt.Errorf("%w: the exporter answered HTTP %d %s", penpot.ErrNeedsSession, status, reason)
}
