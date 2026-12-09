package server

import (
	"os"
	"strconv"
	"strings"
)

// herdr app の依頼の記録に添える、本体の動くマシンの負荷（#585）。
//
// 2026-12-09 にオーナーの herdr app で、ペインの分割に 17 秒かかった。mod の呼んだ hc が遅かったことまでは記録から分かったが、
// その間のマシンの負荷が記録に無く、本体の動くマシンの負荷によるものか、herdr app やつなぐ経路によるものかを分けられなかった。
// このため、mod への依頼（分割とポップアップ）の結果の行（split と opened）に、頼み始めたときと結果を読んだ後の /proc/loadavg の値を添える。

// loadavgPath は、負荷を読むファイルである。
const loadavgPath = "/proc/loadavg"

// loadSample は、/proc/loadavg の 1 回の読み取りである。Avg1、Avg5、Avg15 は 1、5、15 分の load average、
// Running は読んだときに走っていた（実行可能な）スケジューリングの単位の数、Total はその総数である。
type loadSample struct {
	Avg1    float64 `json:"avg1"`
	Avg5    float64 `json:"avg5"`
	Avg15   float64 `json:"avg15"`
	Running int     `json:"running"`
	Total   int     `json:"total"`
}

// readLoad は、loadavgPath を読んで返す。読めないか形が違えば（Linux でない環境など）nil を返す。
func readLoad() *loadSample {
	return readLoadFrom(loadavgPath)
}

// readLoadFrom は、path を /proc/loadavg の形として読んで返す。読めないか形が違えば nil を返す。
func readLoadFrom(path string) *loadSample {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return parseLoad(string(b))
}

// parseLoad は、/proc/loadavg の中身 s（「0.52 0.58 0.59 2/1234 56789」の形）を読む。形が違えば nil を返す。
func parseLoad(s string) *loadSample {
	f := strings.Fields(s)
	if len(f) < 4 {
		return nil
	}
	var l loadSample
	var err error
	for i, p := range []*float64{&l.Avg1, &l.Avg5, &l.Avg15} {
		if *p, err = strconv.ParseFloat(f[i], 64); err != nil {
			return nil
		}
	}
	run, total, ok := strings.Cut(f[3], "/")
	if !ok {
		return nil
	}
	if l.Running, err = strconv.Atoi(run); err != nil {
		return nil
	}
	if l.Total, err = strconv.Atoi(total); err != nil {
		return nil
	}
	return &l
}

// loadKV は、頼み始めたときの負荷 start と結果を読んだ後の負荷 end を、調べるための記録の名前と値の組にする。
// 読めなかった側（nil）の項目は省く。
func loadKV(start, end *loadSample) []any {
	var kv []any
	if start != nil {
		kv = append(kv, "load_start", start)
	}
	if end != nil {
		kv = append(kv, "load_end", end)
	}
	return kv
}
