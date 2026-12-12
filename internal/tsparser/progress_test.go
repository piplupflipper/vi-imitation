package tsparser

import (
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/internal/extmgr"
)

// TestReporterReceiving は、受信の進み具合を、量と速度と百分率で 1 秒に 1 回まで送ることと、間引いた最後の値を次の知らせで送ること、
// 段階が替わるか受信をやり直すと、同じ識別子の begin で始め直して百分率を消すことを確かめる。
//
// req: FR-401
func TestReporterReceiving(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var got []string
		r := &reporter{token: "parser/p", title: "tree-sitter", send: func(p ext.ProgressReportParams) {
			if p.Token != "parser/p" || (p.Title != "") != (p.Kind == ext.ProgressBegin) {
				t.Errorf("識別子か表題が違う: %+v", p)
			}
			pct := "-"
			if p.Percentage != nil {
				pct = fmt.Sprint(*p.Percentage)
			}
			got = append(got, fmt.Sprintf("%s:%s:%s", p.Kind, p.Message, pct))
		}}
		want := func(step string, lines ...string) {
			t.Helper()
			if !slices.Equal(got, lines) {
				t.Errorf("%s: 送ったもの = %q, want %q", step, got, lines)
			}
			got = nil
		}
		start := extmgr.Receiving{Percentage: -1}
		at := func(pct int) extmgr.Receiving {
			return extmgr.Receiving{Percentage: pct, Size: fmt.Sprintf("%d.00 MiB", pct), Speed: "888.00 KiB/s"}
		}

		r.phase("取得している")
		r.receiving(start)
		want("始まり", "begin:取得している:-")
		r.receiving(extmgr.Receiving{Percentage: 0})
		want("量の無い行", "report:取得している:0")
		for i := range 50 {
			time.Sleep(100 * time.Millisecond)
			r.receiving(at(i + 1))
		}
		want("100 ミリ秒ごとの 50 行",
			"report:取得している 10.00 MiB | 888.00 KiB/s:10", "report:取得している 20.00 MiB | 888.00 KiB/s:20", "report:取得している 30.00 MiB | 888.00 KiB/s:30",
			"report:取得している 40.00 MiB | 888.00 KiB/s:40", "report:取得している 50.00 MiB | 888.00 KiB/s:50")
		r.receiving(at(100))
		want("間引く値")
		time.Sleep(time.Second)
		r.receiving(at(100))
		want("間引いた最後の値", "report:取得している 100.00 MiB | 888.00 KiB/s:100")
		time.Sleep(time.Second)
		r.receiving(at(100))
		want("同じ値")

		r.receiving(start)
		r.receiving(start)
		want("受信のやり直し", "begin:取得している:-")
		r.receiving(at(3))
		want("やり直しの後の値", "report:取得している 3.00 MiB | 888.00 KiB/s:3")
		r.phase("ビルドしている")
		want("次の段階", "begin:ビルドしている:-")
		r.receiving(at(4))
		want("段階をまたぐ間引き")
		r.end("用意した", false)
		want("終わり", "end:用意した:-")
	})
}
