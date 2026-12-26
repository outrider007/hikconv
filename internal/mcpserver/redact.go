package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/outrider007/hikconv/internal/lang"
)

func redacted() string { return lang.T("[klíč skryt]", "[key hidden]") }

// redactor je pojistka: nahradí klíč ve všem, co ze serveru odchází, ať se tam dostal jakkoli.
type redactor struct{ r *strings.Replacer }

func newRedactor(key string) redactor {
	if key == "" {
		return redactor{strings.NewReplacer()}
	}
	forms := []string{key}
	if len(key) > 16 { // k šifrování se používá jen prvních 16 bajtů
		forms = append(forms, key[:16])
	}
	for _, f := range slices.Clone(forms) {
		quoted := strconv.Quote(f)
		inJSON, _ := json.Marshal(f)
		forms = append(forms, quoted[1:len(quoted)-1], string(inJSON[1:len(inJSON)-1]))
	}
	// Delší podoby první, jinak by ze zkráceného klíče zbyl konec toho celého.
	slices.SortFunc(forms, func(a, b string) int { return len(b) - len(a) })
	var pairs []string
	for _, f := range forms {
		pairs = append(pairs, f, redacted())
	}
	return redactor{strings.NewReplacer(pairs...)}
}

func (r redactor) text(s string) string { return r.r.Replace(s) }

func (r redactor) middleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		if err != nil {
			return res, r.err(err)
		}
		if call, ok := res.(*mcp.CallToolResult); ok {
			if err := r.result(call); err != nil {
				return nil, err
			}
		}
		return res, nil
	}
}

func (r redactor) err(err error) error {
	if err == nil || r.text(err.Error()) == err.Error() {
		return err
	}
	if wire, ok := errors.AsType[*jsonrpc.Error](err); ok {
		return &jsonrpc.Error{Code: wire.Code, Message: r.text(wire.Message)}
	}
	return errors.New(r.text(err.Error()))
}

func (r redactor) result(res *mcp.CallToolResult) error {
	if raw, ok := res.StructuredContent.(json.RawMessage); ok {
		if r.text(string(raw)) == string(raw) {
			return nil
		}
		// Nahrazuje se až v rozebraných hodnotách, aby klíč podobný číslu nebo názvu pole nerozbil JSON.
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return lang.NewError("odpověď nejde zpracovat", "the answer cannot be processed")
		}
		clean, err := json.Marshal(r.value(v))
		if err != nil {
			return lang.NewError("odpověď nejde zpracovat", "the answer cannot be processed")
		}
		res.StructuredContent = json.RawMessage(clean)
		res.Content = []mcp.Content{&mcp.TextContent{Text: string(clean)}}
		return nil
	}
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			t.Text = r.text(t.Text)
		}
	}
	return nil
}

func (r redactor) value(v any) any {
	switch v := v.(type) {
	case string:
		return r.text(v)
	case []any:
		for i := range v {
			v[i] = r.value(v[i])
		}
	case map[string]any:
		for k := range v {
			v[k] = r.value(v[k])
		}
	}
	return v
}
