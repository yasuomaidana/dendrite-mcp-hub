package penpot_test

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/yasuomaidana/dendrite-mcp-hub/pkg/penpot"
)

// rpcFile is the part of Penpot's get-file answer that the port needs.
type rpcFile struct {
	ID   string `json:"id"`
	Data struct {
		Pages      []string                `json:"pages"`
		PagesIndex map[string]rpcPage      `json:"pagesIndex"`
		Components map[string]rpcComponent `json:"components"`
		TokensLib  map[string]any          `json:"tokensLib"`
	} `json:"data"`
}

type rpcPage struct {
	Name    string              `json:"name"`
	Objects map[string]rpcShape `json:"objects"`
}

type rpcComponent struct {
	Name, Path, VariantID            string
	MainInstanceID, MainInstancePage string
	Deleted                          bool
	VariantProperties                []struct{ Name, Value string }
}

type rpcShape struct {
	ID, Name, Type string
	Selrect        struct{ X, Y, Width, Height float64 }
	Shapes         []string
	ComponentID    string
	MainInstance   bool
	AppliedTokens  map[string]string
	Content        any

	Layout, LayoutFlexDir, LayoutWrapType, LayoutAlignItems, LayoutJustifyContent string

	LayoutGap     struct{ RowGap, ColumnGap float64 }
	LayoutPadding struct{ P1, P2, P3, P4 float64 }
}

func (f rpcFile) pages() []penpot.Page {
	var out []penpot.Page
	for _, id := range f.Data.Pages {
		out = append(out, penpot.Page{ID: id, Name: f.Data.PagesIndex[id].Name})
	}
	return out
}

// tokens lists the definitions that count: see Port.Tokens.
func (f rpcFile) tokens() ([]penpot.Token, error) {
	var meta struct{ TokenSetOrder, ActiveSets []string }
	raw, err := json.Marshal(f.Data.TokensLib["$metadata"])
	if err == nil {
		err = json.Unmarshal(raw, &meta)
	}
	if err != nil {
		return nil, fmt.Errorf("token metadata: %w", err)
	}
	var all []penpot.Token
	for _, set := range meta.TokenSetOrder {
		all = appendTokens(all, set, "", f.Data.TokensLib[set])
	}
	inForce := map[string]string{} // token name -> the last active set that defines it
	for _, t := range all {
		if slices.Contains(meta.ActiveSets, t.Set) {
			inForce[t.Name] = t.Set
		}
	}
	all = slices.DeleteFunc(all, func(t penpot.Token) bool { return inForce[t.Name] != "" && inForce[t.Name] != t.Set })
	for i, t := range all {
		if resolved := resolve(all, t.Value, 8); resolved != t.Value {
			all[i].Resolved = resolved
		}
	}
	return all, nil
}

// appendTokens walks a group of the token library; a node with a $value is a token.
func appendTokens(out []penpot.Token, set, name string, node any) []penpot.Token {
	group, _ := node.(map[string]any)
	value, isToken := group["$value"]
	if isToken {
		t := penpot.Token{Name: name, Type: text(group["$type"]), Set: set, Description: text(group["$description"])}
		if fields := composite(value); fields != nil {
			t.Fields = fields
		} else {
			t.Value = text(value)
		}
		return append(out, t)
	}
	for _, key := range slices.Sorted(maps.Keys(group)) {
		out = appendTokens(out, set, strings.TrimPrefix(name+"."+key, "."), group[key])
	}
	return out
}

// composite gives the fields of an object value, or of the only object in a list, as a single shadow is.
func composite(value any) map[string]string {
	if list, ok := value.([]any); ok && len(list) == 1 {
		value = list[0]
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	fields := map[string]string{}
	for key, field := range object {
		fields[key] = text(field)
	}
	return fields
}

// text writes a simple value, a list of them with commas, or an object as JSON.
func text(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case map[string]any:
		raw, _ := json.Marshal(v) // it was decoded from JSON
		return string(raw)
	case []any:
		var parts []string
		for _, item := range v {
			parts = append(parts, text(item))
		}
		return strings.Join(parts, ", ")
	}
	return fmt.Sprint(v)
}

var alias = regexp.MustCompile(`\{[^{}]+\}`)

func resolve(tokens []penpot.Token, value string, depth int) string {
	return alias.ReplaceAllStringFunc(value, func(ref string) string {
		i := slices.IndexFunc(tokens, func(t penpot.Token) bool { return "{"+t.Name+"}" == ref })
		if i < 0 || depth == 0 {
			return ref
		}
		return resolve(tokens, tokens[i].Value, depth-1)
	})
}

// components makes one component of all variants that share a container.
func (f rpcFile) components() []penpot.Component {
	byID := map[string]*penpot.Component{}
	for _, id := range slices.Sorted(maps.Keys(f.Data.Components)) {
		c := f.Data.Components[id]
		if c.Deleted {
			continue
		}
		key := cmp.Or(c.VariantID, id)
		if byID[key] == nil {
			link := penpot.Link{FileID: f.ID, PageID: c.MainInstancePage, FrameID: cmp.Or(c.VariantID, c.MainInstanceID)}
			byID[key] = &penpot.Component{ID: key, Name: c.Name, Path: c.Path, Link: &link}
		}
		if c.VariantID != "" {
			addVariant(byID[key], id, c)
		}
	}
	var out []penpot.Component
	for _, id := range slices.Sorted(maps.Keys(byID)) {
		out = append(out, *byID[id])
	}
	return out
}

func addVariant(to *penpot.Component, id string, c rpcComponent) {
	v := penpot.Variant{ID: id, FrameID: c.MainInstanceID, Values: map[string]string{}}
	for _, p := range c.VariantProperties {
		v.Values[p.Name] = p.Value
		i := slices.IndexFunc(to.Props, func(have penpot.Prop) bool { return have.Name == p.Name })
		if i < 0 {
			i, to.Props = len(to.Props), append(to.Props, penpot.Prop{Name: p.Name})
		}
		values := append(to.Props[i].Values, p.Value)
		slices.Sort(values)
		to.Props[i].Values = slices.Compact(values)
	}
	to.Variants = append(to.Variants, v)
}

// frames lists the boards of one page, or of every page, nested ones included and without their layers.
func (f rpcFile) frames(pageID string) []penpot.Frame {
	var out []penpot.Frame
	for _, id := range f.Data.Pages {
		if pageID != "" && pageID != id {
			continue
		}
		page := f.Data.PagesIndex[id]
		var visit func(parent rpcShape)
		visit = func(parent rpcShape) {
			for _, childID := range parent.Shapes {
				child := page.Objects[childID]
				if child.Type == "frame" {
					layer := page.layer(child, parent)
					layer.Layers = nil
					out = append(out, penpot.Frame{Link: penpot.Link{FileID: f.ID, PageID: id, FrameID: childID}, Layer: layer})
				}
				visit(child)
			}
		}
		visit(page.Objects[anonymousID]) // the root frame has the zero id
	}
	return out
}

func (f rpcFile) frame(link penpot.Link) (penpot.Frame, error) {
	page := f.Data.PagesIndex[link.PageID]
	s, ok := page.Objects[link.FrameID]
	if !ok || s.Type != "frame" {
		return penpot.Frame{}, fmt.Errorf("%w: frame %s on page %s", penpot.ErrNotFound, link.FrameID, link.PageID)
	}
	return penpot.Frame{Link: link, Layer: page.layer(s, rpcShape{})}, nil
}

// layer converts a shape and everything in it. Penpot's positions are absolute.
func (p rpcPage) layer(s, parent rpcShape) penpot.Layer {
	box := s.Selrect
	l := penpot.Layer{ID: s.ID, Name: s.Name, Type: s.Type, Width: box.Width, Height: box.Height,
		X: box.X - parent.Selrect.X, Y: box.Y - parent.Selrect.Y, Text: content(s.Content), Tokens: s.AppliedTokens}
	if !s.MainInstance {
		l.ComponentID = s.ComponentID
	}
	if s.Layout != "" {
		pad := s.LayoutPadding
		l.Layout = &penpot.Layout{Type: s.Layout, Direction: s.LayoutFlexDir, Wrap: s.LayoutWrapType == "wrap",
			Align: s.LayoutAlignItems, Justify: s.LayoutJustifyContent, RowGap: s.LayoutGap.RowGap, ColumnGap: s.LayoutGap.ColumnGap,
			Padding: []float64{pad.P1, pad.P2, pad.P3, pad.P4}}
	}
	for _, id := range s.Shapes {
		l.Layers = append(l.Layers, p.layer(p.Objects[id], s))
	}
	return l
}

// content is the text of a text shape, which Penpot keeps as a tree of paragraphs.
func content(node any) string {
	object, _ := node.(map[string]any)
	out, _ := object["text"].(string)
	children, _ := object["children"].([]any)
	for _, child := range children {
		out += content(child)
	}
	return out
}
