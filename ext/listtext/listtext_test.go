package listtext_test

import (
	"reflect"
	"testing"

	"github.com/piplupflipper/vi-imitation/ext/listtext"
)

// 改行と不正な UTF-8 を含むパスも、部品に入れられる表示の文字列にする。
func TestCleanLabel(t *testing.T) {
	if got := listtext.CleanLabel("M  a\nb\r\xff.txt"); got != "M  a b �.txt" {
		t.Errorf("CleanLabel = %q", got)
	}
	// 続いた不正なバイトは、まとめて 1 つの U+FFFD にする（doc コメント）。
	if got := listtext.CleanLabel("a\r\nb\xff\xfe"); got != "a  b�" {
		t.Errorf("CleanLabel = %q", got)
	}
}

// 入力を空白で区切り、大文字のある語だけを、大文字と小文字を区別する語にする。
func TestParseQuery(t *testing.T) {
	for _, c := range []struct {
		query string
		want  []listtext.Term
	}{
		{"", nil},
		{" \t ", nil},
		{"  foo  Bar　日本 ", []listtext.Term{
			{Runes: []rune("foo")},
			{Runes: []rune("Bar"), Exact: true},
			{Runes: []rune("日本")},
		}},
	} {
		if got := listtext.ParseQuery(c.query); !reflect.DeepEqual(got, c.want) {
			t.Errorf("ParseQuery(%q) = %v, want %v", c.query, got, c.want)
		}
	}
}
