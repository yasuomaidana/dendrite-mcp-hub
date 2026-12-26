// Package upstream proxies external MCP servers: it connects to each configured entry over stdio or streamable
// HTTP, lists the entry's tools on a hub server as <entry name>_<tool> and forwards calls to them. An entry that
// is down never stops the hub; a status tool says which entries answer and why the others do not.
package upstream

import (
	"errors"
	"net/url"
	"strings"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/mcpclient"
)

// Entry is one external MCP server. It has either a Command (stdio child) or a URL (streamable HTTP).
type Entry struct {
	// Name is the prefix of the entry's tools and its key in the status.
	Name    string   `json:"name"`
	Command string   `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`
	// PassEnv names the variables of the host's environment that the child of a Command gets. Nil passes all of
	// them, also access tokens and API keys; an empty list passes none. Names are compared without regard to case,
	// because proxy and npm variables are written both ways. NodeEnv and BunEnv are
	// the lists for a server that runs through npx or bunx.
	PassEnv []string `json:"pass_env,omitzero"`
	// URL is the MCP endpoint. Its credentials and query, which can carry a key, are left out of every message.
	URL string `json:"url,omitempty"`
	// FailurePrefix is for a server that reports a failed call as an ordinary text answer: a text that starts
	// with it is returned as a tool error.
	FailurePrefix string `json:"failure_prefix,omitempty"`
	// Problem says why the entry cannot work and what to do about it, when its host knows that beforehand, such as a
	// program that is not installed. The entry is then not contacted or started, and the status shows the text,
	// unless the entry is disabled.
	Problem string `json:"problem,omitempty"`
	// Disabled entries are listed in the status and never contacted or started.
	Disabled bool `json:"disabled,omitempty"`
}

// OfficialPenpotPackage is the npm package of Penpot's own MCP server at the version the entry is tested with
// (go test -tags penpotlive ./pkg/upstream). It is the only place that names the version.
const OfficialPenpotPackage = "@penpot/mcp@2.15.4"

// OfficialPenpot is Penpot's own MCP server (npm @penpot/mcp) at its default local address. It is disabled: it
// only works while a person keeps a browser tab open with the Penpot plugin connected, so no automated path may
// depend on it (docs/adr/0001-penpot-mcp-deployment.md). A host opts in by clearing Disabled. Its name keeps
// its tools apart from the hub's own penpot_* set. The server answers a failed call, such as one without that
// browser tab, with an ordinary text, which FailurePrefix turns into a tool error.
func OfficialPenpot() Entry {
	return Entry{Name: "official_penpot", URL: "http://localhost:4401/mcp", FailurePrefix: "Tool execution failed: ", Disabled: true, PassEnv: NodeEnv()}
}

// check says what is wrong with the entry; its own messages never quote the URL.
func (e Entry) check() error {
	if e.Problem != "" && e.Disabled {
		return nil // nobody asked for it, so what it lacks does not matter
	}
	if e.Problem != "" {
		return errors.New(e.Problem)
	}
	if (e.Command == "") == (e.URL == "") {
		return errors.New("the entry needs either a command or a url")
	}
	if e.URL == "" {
		return nil
	}
	if u, err := url.Parse(e.URL); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("the url is not a valid http or https address")
	}
	return nil
}

// open starts the child process, or prepares the HTTP transport, which connects on first use.
func (e Entry) open() (mcpclient.Transport, error) {
	if e.URL != "" {
		return mcpclient.NewStreamableHTTPTransport(e.URL, nil), nil
	}
	return mcpclient.NewStdioTransportEnv(e.environment(), e.Command, e.Args...)
}

// explain is err as text without the credentials and the query of the entry's URL.
func (e Entry) explain(err error) string {
	msg := err.Error()
	u, perr := url.Parse(e.URL)
	if perr != nil || e.URL == "" {
		return msg
	}
	if u.User != nil {
		msg = strings.ReplaceAll(msg, u.User.String()+"@", "")
	}
	if u.RawQuery != "" {
		msg = strings.ReplaceAll(msg, "?"+u.RawQuery, "")
	}
	return msg
}
