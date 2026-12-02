// priority.go は、スクリプトから decoration/set の重ねる順（ext.Decoration.Priority）の 0 と省いた値を書けることを確かめるスクリプトである。
// テストだけで使う。
package main

import (
	"context"
	"log"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/server"
)

func main() {
	s := server.New()
	// 範囲の外の重ねる順は SetDecorations が送らずに誤りを返し、0 と省いた値と 150 の一覧は送る。
	// 誤りが返り、送れたときだけ OK を返す。
	s.TextObject("priority.send", func(_ context.Context, _ *server.Buffer, p *ext.TextObjectResolveParams) (ext.TextObjectResolveResult, error) {
		r := ext.Range{Start: ext.Position{Line: 0, Byte: 0}, End: ext.Position{Line: 0, Byte: 1}}
		bad := s.SetDecorations(ext.DecorationSetParams{Buffer: p.Buffer, Version: p.Version, Decorations: []ext.Decoration{
			{Range: r, Style: "keyword", Priority: ext.DecorationPriority(70000)},
		}})
		good := s.SetDecorations(ext.DecorationSetParams{Buffer: p.Buffer, Version: p.Version, Decorations: []ext.Decoration{
			{Range: r, Style: "keyword", Priority: ext.DecorationPriority(0)},
			{Range: r, Style: "keyword"},
			{Range: r, Style: "keyword", Priority: ext.DecorationPriority(150)},
		}})
		return ext.TextObjectResolveResult{OK: bad != nil && good == nil, Range: r}, nil
	})
	if err := s.Run(context.Background()); err != nil {
		log.Fatal(err)
	}
}
