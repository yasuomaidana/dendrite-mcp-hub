// Package penpot offers a Penpot design to agents as read-only penpot_* MCP tools.
//
// The hub does not talk to Penpot itself. A host implements Port over the Penpot RPC API
// (docs/adr/0001-penpot-mcp-deployment.md, point 2) and passes it to Register.
package penpot

import (
	"context"
	"errors"
)

// A Port wraps these errors so that the tools can say what to do next.
var (
	// ErrNotConfigured means the host has no Penpot address, or no access token that Penpot accepts.
	ErrNotConfigured = errors.New("penpot is not configured")
	// ErrUnreachable means Penpot did not answer.
	ErrUnreachable = errors.New("penpot is unreachable")
	// ErrNotFound means Penpot has no such file, page or frame.
	ErrNotFound = errors.New("not found in penpot")
	// ErrNeedsSession means Penpot does this only for a signed-in user, not for an access token. The exporter of
	// Penpot 2.18 is such a case: it passes its caller's session cookie on and has no way to pass a token.
	ErrNeedsSession = errors.New("penpot needs a signed-in session for this, an access token is not enough")
)

// Port reads designs from Penpot. Implementations are safe for concurrent use and honour the context.
type Port interface {
	// Files lists the design files the account can read.
	Files(ctx context.Context) ([]File, error)
	// Pages lists the pages of a file.
	Pages(ctx context.Context, fileID string) ([]Page, error)
	// Tokens lists the design tokens of a file in token-set order. The host resolves precedence: the definition
	// in the last active set wins and is the only one listed for its name. When no active set defines a name,
	// every definition of it is listed, once for each set.
	Tokens(ctx context.Context, fileID string) ([]Token, error)
	// Components lists the library components of a file, one entry for all variants of a component.
	Components(ctx context.Context, fileID string) ([]Component, error)
	// Frames lists the boards of a page without their layers, nested boards included and Penpot's root frame left
	// out; an empty pageID means every page.
	Frames(ctx context.Context, fileID, pageID string) ([]Frame, error)
	// Frame reads one frame with its layers. The link names the file, the page and the frame.
	Frame(ctx context.Context, link Link) (Frame, error)
	// ExportSVG renders one frame as an SVG document. A host that has only an access token wraps ErrNeedsSession.
	ExportSVG(ctx context.Context, link Link) (string, error)
}

// Link points at a place in a design: a file, and optionally a page and a frame (a Penpot board) in it.
type Link struct {
	FileID  string `json:"file_id"`
	PageID  string `json:"page_id,omitempty"`
	FrameID string `json:"frame_id,omitempty"`
	// URL opens the place in Penpot. Reads ignore it.
	URL string `json:"url,omitempty"`
}

// File is a design file.
type File struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Project string `json:"project,omitempty"`
	Team    string `json:"team,omitempty"`
	// Revision grows with every change of the file.
	Revision int `json:"revision,omitempty"`
}

// Page is one page of a design file.
type Page struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Token is a design token.
type Token struct {
	// Name is the dotted path, such as "color.brand.primary".
	Name string `json:"name"`
	// Type is Penpot's token type, such as "color", "spacing" or "borderRadius".
	Type string `json:"type"`
	// Value is the value as written; it may refer to other tokens as "{color.base}".
	Value string `json:"value,omitempty"`
	// Resolved is Value with every alias replaced, when that differs. Arithmetic is not evaluated.
	Resolved string `json:"resolved,omitempty"`
	// Fields replaces Value for a composite token: a typography token has "fontSize", "fontFamily" and so on.
	// The host converts them from the compact JSON that its own design types keep in the value. A shadow token
	// is a list in Penpot: one with a single shadow has the fields of that shadow, "offsetX" and so on.
	Fields map[string]string `json:"fields,omitempty"`
	// Set is the token set that defines the token.
	Set         string `json:"set,omitempty"`
	Description string `json:"description,omitempty"`
}

// Component is a library component as a developer sees it: all variants of a group are one component.
type Component struct {
	// ID is the component's id, or the id of the variant container when there are variants.
	ID   string `json:"id"`
	Name string `json:"name"`
	// Path is the group the component is filed under, such as "Forms / Inputs".
	Path        string `json:"path,omitempty"`
	Description string `json:"description,omitempty"`
	// Link points at the frame of the main instance, or at the variant container.
	Link *Link `json:"link,omitempty"`
	// Props are the variant properties and the values each one takes.
	Props    []Prop    `json:"props,omitempty"`
	Variants []Variant `json:"variants,omitempty"`
}

// Prop is a variant property, such as "state" with the values "default" and "hover".
type Prop struct {
	Name string `json:"name"`
	// Values are sorted.
	Values []string `json:"values"`
}

// Variant is one variant of a component; ID is the Penpot component id of the variant itself.
type Variant struct {
	ID      string            `json:"id"`
	FrameID string            `json:"frame_id"`
	Values  map[string]string `json:"values"`
}

// Frame is a frame (a Penpot board) and its layout specification.
type Frame struct {
	Link Link `json:"link"`
	Layer
}

// Layer is one node of a frame. Positions are relative to the parent, lengths are in pixels.
type Layer struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Type   string  `json:"type"` // Penpot's shape type: frame, group, text, rect, path, ...
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	Layout *Layout `json:"layout,omitempty"`
	Text   string  `json:"text,omitempty"`
	// ComponentID is set on an instance of a library component.
	ComponentID string `json:"component_id,omitempty"`
	// Tokens maps a property to the name of the token applied to it, such as "fill": "color.brand.primary".
	Tokens map[string]string `json:"tokens,omitempty"`
	Layers []Layer           `json:"layers,omitempty"`
	// OmittedLayers counts the layers below this one that a tool left out to respect its limits.
	OmittedLayers int `json:"omitted_layers,omitempty"`
}

// Layout is how a layer places its children.
type Layout struct {
	Type      string  `json:"type"` // flex or grid
	Direction string  `json:"direction,omitempty"`
	Wrap      bool    `json:"wrap,omitempty"`
	Align     string  `json:"align,omitempty"`
	Justify   string  `json:"justify,omitempty"`
	RowGap    float64 `json:"row_gap,omitempty"`
	ColumnGap float64 `json:"column_gap,omitempty"`
	// Padding is top, right, bottom, left.
	Padding []float64 `json:"padding,omitempty"`
}
