package server

import (
	"os"
	"path/filepath"
	"testing"
)

// /proc/loadavg の形を読む。形が違えば nil を返す（#585）。
func TestParseLoad(t *testing.T) {
	got := parseLoad("0.52 1.58 12.00 3/1234 56789\n")
	want := loadSample{Avg1: 0.52, Avg5: 1.58, Avg15: 12, Running: 3, Total: 1234}
	if got == nil || *got != want {
		t.Errorf("parseLoad = %+v, want %+v", got, want)
	}
	for _, s := range []string{"", "0.52 0.58 0.59", "x 0.58 0.59 1/2 3", "0.52 0.58 0.59 12 3", "0.52 0.58 0.59 a/2 3", "0.52 0.58 0.59 1/b 3"} {
		if got := parseLoad(s); got != nil {
			t.Errorf("parseLoad(%q) = %+v, want nil", s, got)
		}
	}
}

// 読めないファイルは nil を返し、記録の項目を省く（Linux でない環境。#585）。
func TestReadLoadMissing(t *testing.T) {
	if got := readLoadFrom(filepath.Join(t.TempDir(), "loadavg")); got != nil {
		t.Errorf("readLoadFrom = %+v, want nil", got)
	}
	p := filepath.Join(t.TempDir(), "loadavg")
	if err := os.WriteFile(p, []byte("0.10 0.20 0.30 1/50 99\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readLoadFrom(p); got == nil || got.Total != 50 {
		t.Errorf("readLoadFrom = %+v, want total 50", got)
	}
	if kv := loadKV(nil, nil); len(kv) != 0 {
		t.Errorf("loadKV(nil, nil) = %v, want 空", kv)
	}
	s := &loadSample{Avg1: 1}
	if kv := loadKV(nil, s); len(kv) != 2 || kv[0] != "load_end" || kv[1] != s {
		t.Errorf("loadKV(nil, s) = %v, want load_end だけ", kv)
	}
}
