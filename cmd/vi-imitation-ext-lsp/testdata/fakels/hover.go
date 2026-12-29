package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path"
	"slices"
	"time"

	"github.com/piplupflipper/vi-imitation/internal/rpc"
)

var hoverFile = flag.String("hover", "", "ホバーに使う問い合わせの答えのファイル（hoverAnswers の形の JSON）。問い合わせのたびに読む")

// hoverAnswers は、-hover のファイルの形である。
//
// textDocument/definition、documentSymbol、hover に、項目の値をそのまま答える。
// documentSymbol と hover は、didOpen を受け取っていない文書には、ty 0.0.39 と同じ誤り（-32602）を返す。
type hoverAnswers struct {
	// Definition は、textDocument/definition の答えである。
	Definition json.RawMessage `json:"definition"`
	// Symbols は、ファイルの名前（パスの最後の要素）から、textDocument/documentSymbol の答えへの対応である。
	Symbols map[string]json.RawMessage `json:"symbols"`
	// Hover は、"ファイルの名前:行:文字" から、textDocument/hover の答えへの対応である。
	Hover map[string]json.RawMessage `json:"hover"`
	// Wait は、メソッドから、そのファイルができるまで答えを待たせるパスへの対応である。
	// 待つ間に取り消されたら、"<メソッド> cancelled" の行を書いて誤りを返す。
	Wait map[string]string `json:"wait"`
	// Fail は、誤りを返すメソッドである。
	Fail []string `json:"fail"`
	// Without は、initialize の答えの能力から除く項目（"definitionProvider" など）である。
	Without []string `json:"without"`
}

// readHover は、-hover のファイルを読む。-hover が無いか、読めなければ nil を返す。
func readHover() *hoverAnswers {
	if *hoverFile == "" {
		return nil
	}
	data, err := os.ReadFile(*hoverFile)
	var a hoverAnswers
	if err == nil {
		err = json.Unmarshal(data, &a)
	}
	if err != nil {
		logEntry("hover file error", err.Error())
		return nil
	}
	return &a
}

// answerHover は、-hover のファイルに答えのあるリクエストに答え、答えたかを返す。
func answerHover(ctx context.Context, req *rpc.Request, reply rpc.Replier) bool {
	switch req.Method {
	case "textDocument/definition", "textDocument/documentSymbol", "textDocument/hover":
	default:
		return false
	}
	a := readHover()
	if a == nil {
		return false
	}
	var p struct {
		TextDocument struct{ URI string } `json:"textDocument"`
		Position     pos                  `json:"position"`
	}
	_ = json.Unmarshal(req.Params, &p)
	mu.Lock()
	_, open := docs[p.TextDocument.URI]
	mu.Unlock()
	name := path.Base(p.TextDocument.URI)
	var res json.RawMessage
	var rerr error
	switch {
	case slices.Contains(a.Fail, req.Method):
		rerr = &rpc.Error{Code: -32603, Message: "failed"}
	case req.Method == "textDocument/definition":
		res = a.Definition
	case !open:
		rerr = &rpc.Error{Code: rpc.CodeInvalidParams, Message: p.TextDocument.URI + " is not open in the session"}
	case req.Method == "textDocument/documentSymbol":
		res = a.Symbols[name]
	default:
		res = a.Hover[fmt.Sprintf("%s:%d:%d", name, p.Position.Line, p.Position.Character)]
	}
	wait := a.Wait[req.Method]
	if wait == "" {
		// 待たせない答えは、実物の言語サーバーと同じく、受け取った順に返す。
		_ = reply(res, rerr)
		return true
	}
	answerLater(ctx, func() {
		for {
			if _, err := os.Stat(wait); err == nil {
				break
			}
			select {
			case <-time.After(2 * time.Millisecond):
			case <-ctx.Done():
				logEntry(req.Method+" cancelled", nil)
				_ = reply(nil, &rpc.Error{Code: -32800, Message: "cancelled"})
				return
			}
		}
		_ = reply(res, rerr)
	})
	return true
}
