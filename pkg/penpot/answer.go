package penpot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// maxErrorRunes limits the text of an error, which may quote a whole answer of Penpot.
const maxErrorRunes = 500

// envelopeBytes is room for the fields of a listing around its items.
const envelopeBytes = 60

// listing is one part of a list; NextOffset is set when there is more.
type listing struct {
	Total      int               `json:"total"`
	NextOffset int               `json:"next_offset,omitempty"`
	Items      []json.RawMessage `json:"items"`
}

// list renders the items whose name matches the query, from the requested offset on, as many as fit.
func list[T any](items []T, err error, r request, name func(T) string) (string, error) {
	if err != nil {
		return "", err
	}
	var matches []T
	for _, item := range items {
		if strings.Contains(strings.ToLower(name(item)), strings.ToLower(r.Query)) {
			matches = append(matches, item)
		}
	}
	out := listing{Total: len(matches), Items: []json.RawMessage{}}
	room := r.limit - envelopeBytes
	for i := max(r.Offset, 0); i < len(matches); i++ {
		text, err := compact(matches[i])
		if err != nil {
			return "", err
		}
		if room -= len(text) + 1; room < 0 {
			if len(out.Items) == 0 {
				return "", fmt.Errorf("item %d is over the limit of %d bytes; continue with offset %d", i, r.limit, i+1)
			}
			out.NextOffset = i
			break
		}
		out.Items = append(out.Items, json.RawMessage(text))
	}
	return compact(out)
}

// whole passes a text that is of no use in parts, or an error with advice when it is over the limit.
func whole(text string, err error, r request, advice string) (string, error) {
	if err != nil {
		return "", err
	}
	if len(text) > r.limit {
		return "", fmt.Errorf("the answer has %d bytes, over the limit of %d bytes; %s", len(text), r.limit, advice)
	}
	return text, nil
}

// outline renders a frame down to the requested depth, or to the depth that fits the limit.
func outline(frame Frame, r request) (string, error) {
	depth := height(frame.Layer)
	if r.Depth != nil {
		depth = max(0, min(depth, *r.Depth))
	}
	for ; ; depth-- {
		text, err := compact(Frame{Link: frame.Link, Layer: prune(frame.Layer, depth)})
		if err != nil || len(text) <= r.limit || depth == 0 {
			return whole(text, err, r, "open the frame in Penpot")
		}
	}
}

// height is how many levels of layers are below a layer.
func height(l Layer) int {
	levels := 0
	for _, child := range l.Layers {
		levels = max(levels, 1+height(child))
	}
	return levels
}

// prune copies a layer with depth levels below it and counts what it leaves out.
func prune(l Layer, depth int) Layer {
	if depth == 0 {
		l.OmittedLayers += count(l.Layers)
		l.Layers = nil
		return l
	}
	kept := make([]Layer, len(l.Layers))
	for i, child := range l.Layers {
		kept[i] = prune(child, depth-1)
	}
	l.Layers = kept
	return l
}

func count(layers []Layer) int {
	n := len(layers)
	for _, l := range layers {
		n += count(l.Layers)
	}
	return n
}

// compact is JSON on one line, with <, > and & as they are.
func compact(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	err := enc.Encode(v)
	return strings.TrimSpace(buf.String()), err
}

// explain is the text of a failure: what happened, what to do about it, and none of the secrets.
func explain(err error, secrets []string) string {
	text := err.Error()
	for _, secret := range secrets {
		if secret != "" {
			text = strings.NewReplacer(secret, "[redacted]", url.QueryEscape(secret), "[redacted]").Replace(text)
		}
	}
	if r := []rune(text); len(r) > maxErrorRunes {
		text = string(r[:maxErrorRunes]) + "…"
	}
	var network net.Error
	switch {
	case errors.Is(err, ErrNotConfigured):
		return text + ". Ask for a Penpot address and access token to be set on the host"
	case errors.Is(err, ErrNotFound):
		return text + ". Look the id up with penpot_files, penpot_pages or penpot_frames"
	case errors.Is(err, ErrNeedsSession):
		return text + ". Read the frame with penpot_frame, or ask a person to export it in Penpot"
	case errors.Is(err, ErrUnreachable):
		return text + ". Check that Penpot is running, then try again"
	case errors.As(err, &network), errors.Is(err, context.DeadlineExceeded):
		return ErrUnreachable.Error() + ": " + text + ". Check that Penpot is running, then try again"
	}
	return text
}
