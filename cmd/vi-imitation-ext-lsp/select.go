package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/piplupflipper/vi-imitation/ext"
	"github.com/piplupflipper/vi-imitation/ext/project"
)

// プロジェクトの宣言で言語サーバーを選ぶ（FR-395）。
//
// 同じファイルの種類を受け持つ言語サーバーを複数書ける。そのうち、起動する条件（serverConfig.When）を書いたものを「条件付きの候補」、
// 書かないものを「条件の無い候補」と呼ぶ。1 つのファイルの種類に、利用者の条件の無い候補は 1 つまでである（assignFileTypes）。
// ファイルを開いたとき、条件付きの候補を名前の順に調べ、条件に合った最初の候補を選ぶ。
// どれも合わなければ条件の無い候補を選び、それも無ければ、そのファイルには言語サーバーを使わない。
// 選ばなかった言語サーバーは起動しない（client を作らない）。
//
// 条件は、候補ごとの根（rootFor。:lsp.root で指定した根を含む）から調べる（オーナーの nvim の resolver.lua と同じ起点）。
// 結果は、言語サーバーの名前と根の組ごとに覚えて使い回す（見つからなかった結果も覚える）。:lsp.root（引数あり）を打つと忘れる。
// 依存を入れた後や pyproject.toml を書き換えた後は、:lsp.root --markers を打つと、呼んだバッファと、
// 同じ言語サーバーと根の同じファイルの種類のバッファの言語サーバーを選び直す（reselect）。:e! やほかのファイルを開くだけでは選び直さない。
// :lsp.root <ディレクトリ> は、開いているバッファの言語サーバーを選び直さない（根だけを決め直す）。
//
// 言語の名前で分けた処理は持たない。条件は TOML の表と npm のパッケージの版の 2 種類で、どちらも設定に名前を書く。

// serverCondition は、言語サーバーを起動する条件である（FR-395）。書いた条件のすべてに合うときに、条件に合ったものとする。
type serverCondition struct {
	// TOML は、TOML のファイルが表を持つかの条件である。
	TOML *tomlCondition `json:"toml,omitempty"`
	// NPM は、npm のパッケージの版の範囲の条件である。
	NPM *npmCondition `json:"npm,omitempty"`
}

// tomlCondition は、根から親へ File をたどり、Tables の鍵のどれかを持つ最初のファイルで判定する条件である
// （オーナーの nvim の「最寄りの宣言を採る」と同じ）。
// そのファイルで、Tables の鍵ごとに、表を持つかが値（true なら持つ、false なら持たない）と一致すれば合う。
// 鍵のどれも持つファイルが無ければ、どの表も持たないものとして判定する（値がすべて false の条件だけが合う）。
//
// 表を持つとは、鍵の表そのものか、その下の表か値を書いていることである。
// tool.ty なら、[tool.ty]、[tool.ty.rules]、[[tool.ty.overrides]]、[tool] の下の ty.x = 1、最上位の tool.ty.x = 1 のどれでもよい。
// インラインの表の中身（tool = { ty = {} }）は読まない。鍵は "." で区切り、"." を含む名前の鍵は書けない。
type tomlCondition struct {
	// File は、たどるファイルの名前である（例: "pyproject.toml"）。パスの区切りを含めない。
	File string `json:"file"`
	// Tables は、表の鍵（例: "tool.ty"）から、その表を持つべきか（true）持たないべきか（false）への対応である。
	Tables map[string]bool `json:"tables"`
}

// npmCondition は、npm のパッケージの版の範囲の条件である。
// 根から Git の根まで親へ node_modules/<Package>/package.json を探し（FR-300 の Node の実行ファイルの探索と同じ範囲）、
// 最初に見つかったものの version が Version の範囲に入れば合う。見つからなければ合わない。
type npmCondition struct {
	// Package は、パッケージの名前である（例: "typescript"、"@vtsls/language-server"）。
	Package string `json:"package"`
	// Version は、版の範囲である（例: ">=7"、">=5 <7"、"<5 || >=7"）。書き方は parseVersionRange にある。
	Version string `json:"version"`

	// rng は、Version を読んだものである（parseSettings が埋める）。
	rng versionRange
}

// verdict は、条件付きの候補の条件を調べた結果である。
type verdict struct {
	match bool
	// reason は、合ったか合わなかったかの理由である（:lsp.root の表示に使う）。
	reason string
}

// validate は、条件の書き方を確かめ、版の範囲を読む。name は誤りの文言に入れる言語サーバーの名前である。
func (w *serverCondition) validate(name string) error {
	var errs []error
	if w.TOML == nil && w.NPM == nil {
		errs = append(errs, fmt.Errorf("servers.%s.when に条件（toml か npm）が無い", name))
	}
	if t := w.TOML; t != nil {
		if t.File == "" || t.File == "." || t.File == ".." || strings.ContainsRune(t.File, '/') || strings.ContainsRune(t.File, filepath.Separator) {
			errs = append(errs, fmt.Errorf("servers.%s.when.toml.file はファイルの名前（例: pyproject.toml）でない: %q", name, t.File))
		}
		if len(t.Tables) == 0 {
			errs = append(errs, fmt.Errorf("servers.%s.when.toml.tables が空である", name))
		}
		for _, k := range slices.Sorted(maps.Keys(t.Tables)) {
			if slices.Contains(strings.Split(k, "."), "") {
				errs = append(errs, fmt.Errorf("servers.%s.when.toml.tables の鍵は表の名前を . でつないだ形（例: tool.ty）でない: %q", name, k))
			}
		}
	}
	if n := w.NPM; n != nil {
		if n.Package == "" || strings.HasPrefix(n.Package, ".") || strings.Contains(n.Package, "..") {
			errs = append(errs, fmt.Errorf("servers.%s.when.npm.package はパッケージの名前でない: %q", name, n.Package))
		}
		rng, err := parseVersionRange(n.Version)
		if err != nil {
			errs = append(errs, fmt.Errorf("servers.%s.when.npm.version: %w", name, err))
		}
		n.rng = rng
	}
	return errors.Join(errs...)
}

// evaluate は、根 root で条件を調べる。ループから呼ぶ（読むのは小さいファイルだけである）。
//
// req: FR-395
func (w *serverCondition) evaluate(root string) verdict {
	var reasons []string
	match := true
	if w.TOML != nil {
		ok, reason := w.TOML.evaluate(root)
		match = match && ok
		reasons = append(reasons, reason)
	}
	if w.NPM != nil {
		ok, reason := w.NPM.evaluate(root)
		match = match && ok
		reasons = append(reasons, reason)
	}
	return verdict{match: match, reason: strings.Join(reasons, "、")}
}

// evaluate は、根 root から親へ t.File をたどり、t.Tables の鍵のどれかを持つ最初のファイルで判定する。
// たどり方は ext/project の Root（他の利用者が書けるディレクトリで止まる）に任せる。読めないファイルは、合わないものとする。
func (t *tomlCondition) evaluate(root string) (bool, string) {
	keys := slices.Sorted(maps.Keys(t.Tables))
	paths := make([][]string, len(keys))
	for i, k := range keys {
		paths[i] = strings.Split(k, ".")
	}
	for dir := root; ; {
		d, err := project.Root(dir, []string{t.File})
		if err != nil {
			if errors.Is(err, fs.ErrPermission) {
				return false, fmt.Sprintf("%s を探せない（%v）", t.File, err)
			}
			break
		}
		file := filepath.Join(d, t.File)
		data, err := os.ReadFile(file)
		if err != nil {
			return false, fmt.Sprintf("%s を読めない（%v）", file, err)
		}
		has := tomlHasTables(data, paths)
		if slices.Contains(has, true) {
			var got []string
			match := true
			for i, k := range keys {
				if has[i] {
					got = append(got, "["+k+"]")
				}
				match = match && has[i] == t.Tables[k]
			}
			return match, fmt.Sprintf("%s に %s がある", file, strings.Join(got, " と "))
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		dir = parent
	}
	match := true
	for _, k := range keys {
		match = match && !t.Tables[k]
	}
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = "[" + k + "]"
	}
	return match, fmt.Sprintf("%s に %s の宣言が無い", t.File, strings.Join(names, " も "))
}

// evaluate は、根 root から Git の根まで node_modules/<Package>/package.json を探し、その version が範囲に入るかを返す。
// Git の作業ツリーの外では探さない（ext/project の Find の KindNode と同じ範囲）。
func (n *npmCondition) evaluate(root string) (bool, string) {
	notFound := fmt.Sprintf("node_modules/%s が無い", n.Package)
	gitRoot, err := project.GitRoot(root)
	if err != nil {
		return false, notFound + "（Git の作業ツリーの外）"
	}
	rel := filepath.Join("node_modules", filepath.FromSlash(n.Package), "package.json")
	d, err := project.Root(root, []string{rel})
	if err != nil || !within(d, gitRoot) {
		return false, notFound
	}
	file := filepath.Join(d, rel)
	data, err := os.ReadFile(file)
	if err != nil {
		return false, fmt.Sprintf("%s を読めない（%v）", file, err)
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if err = json.Unmarshal(data, &pkg); err != nil {
		return false, fmt.Sprintf("%s を読めない（%v）", file, err)
	}
	v, err := parseVersion(pkg.Version)
	if err != nil {
		return false, fmt.Sprintf("%s の版 %q を読めない", file, pkg.Version)
	}
	if n.rng.contains(v) {
		return true, fmt.Sprintf("%s の版 %s が %s に入る", file, pkg.Version, n.Version)
	}
	return false, fmt.Sprintf("%s の版 %s が %s に入らない", file, pkg.Version, n.Version)
}

// choose は、ファイルの種類 fileType、パス path のファイルを受け持つ言語サーバーの名前と根を選ぶ（このファイルの冒頭）。ループから呼ぶ。
// 受け持つ言語サーバーが無ければ ok は false である。
// 選んだ言語サーバーと根の組に、選んだ理由を覚える（describeRoot が出す）。条件付きの候補の無いファイルの種類では、理由は空である。
//
// req: FR-395
func (x *extension) choose(fileType, path string) (name, root string, ok bool) {
	var rejected []string
	for _, cand := range x.cfg.conditional[fileType] {
		sc := x.cfg.servers[cand]
		r := x.rootFor(cand, sc, path)
		key := clientKey{server: cand, root: r}
		v, seen := x.verdicts[key]
		if !seen {
			v = sc.When.evaluate(r)
			if x.verdicts == nil {
				x.verdicts = make(map[clientKey]verdict)
			}
			x.verdicts[key] = v
		}
		if v.match {
			x.setReason(key, "条件に合った: "+v.reason)
			return cand, r, true
		}
		rejected = append(rejected, fmt.Sprintf("%s は %s", cand, v.reason))
	}
	name, ok = x.cfg.byFileType[fileType]
	if !ok {
		if len(rejected) > 0 {
			x.logf("%s: no language server: %s", path, strings.Join(rejected, "; "))
		}
		return "", "", false
	}
	root = x.rootFor(name, x.cfg.servers[name], path)
	reason := ""
	if len(rejected) > 0 {
		reason = "条件付きの候補に合わなかった: " + strings.Join(rejected, "。")
	}
	x.setReason(clientKey{server: name, root: root}, reason)
	return name, root, true
}

// reselect は、lsp.root --markers を呼んだバッファ buf の言語サーバーを、条件を調べ直して選び直す（FR-395）。ループから呼ぶ。
// 呼ぶ前に、条件の結果（x.verdicts）を忘れておく。
// buf に選んだ言語サーバーが今の client c の言語サーバーと同じなら、何もせずに 0 を返す。
// 違えば、c が受け持つ buf と同じファイルの種類のバッファのうち、選び直すと c の言語サーバーでなくなるものを、
// 選んだ言語サーバーと根の client へ移し（take と adopt。languageId は移す先の設定で作り直す）、移した数を返す。
// 受け持つ文書が無くなった c は止める（retire）。
//
// worktree を作った直後（node_modules が無い）に開いたファイルで vtsls を選び、pnpm install の後に打つと、tsgo へ移る。
// 根を指定する lsp.root <ディレクトリ> では選び直さない。
//
// req: FR-395
func (x *extension) reselect(c *client, buf ext.BufferID) int {
	fileType, path, ok := c.docOf(buf)
	if !ok {
		return 0
	}
	if name, _, ok := x.choose(fileType, path); !ok || name == c.server {
		return 0
	}
	moved := 0
	for _, id := range slices.Sorted(maps.Keys(x.byBuffer)) {
		if x.byBuffer[id] != c {
			continue
		}
		ft, p, ok := c.docOf(id)
		if !ok || ft != fileType {
			continue
		}
		name, root, ok := x.choose(ft, p)
		if !ok || name == c.server {
			continue
		}
		d := c.take(id)
		if d == nil {
			continue
		}
		d.languageID = x.cfg.servers[name].languageID(ft)
		nc := x.clientAt(name, root)
		nc.adopt(d)
		x.byBuffer[id] = nc
		moved++
	}
	if moved > 0 && c.idle() {
		x.retire(c)
	}
	return moved
}

// docOf は、バッファ id の文書のファイルの種類とパスを返す。受け持っていなければ ok は false である。
func (c *client) docOf(id ext.BufferID) (fileType, path string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	d, ok := c.docs[id]
	if !ok {
		return "", "", false
	}
	return d.fileType, d.path, true
}

// setReason は、言語サーバーと根の組 key を選んだ理由を覚える。空なら忘れる。
func (x *extension) setReason(key clientKey, reason string) {
	if reason == "" {
		delete(x.reasons, key)
		return
	}
	if x.reasons == nil {
		x.reasons = make(map[clientKey]string)
	}
	x.reasons[key] = reason
}

// tomlHasTables は、TOML の文書 data が、paths の表（鍵を区切ったもの）のそれぞれを持つかを返す。
// 表の見出し（[a.b]、[[a.b]]）と、鍵と値の行の鍵（今の表の下の a.b = …）を読み、その鍵の場所が paths[i] かその下なら、i を持つとする。
// 値は読み飛ばす（文字列、複数行の文字列、配列とインラインの表の入れ子を数える）。インラインの表の中の鍵は数えない。
// 文書が TOML として正しいかは確かめない。読めない行は飛ばす。
func tomlHasTables(data []byte, paths [][]string) []bool {
	has := make([]bool, len(paths))
	record := func(key []string) {
		for i, p := range paths {
			if len(key) >= len(p) && slices.Equal(key[:len(p)], p) {
				has[i] = true
			}
		}
	}
	s := tomlScanner{data: data}
	var table []string
	for !s.eof() {
		s.skipSpace()
		switch s.peek() {
		case '\n', '\r':
			s.pos++
		case '#':
			s.skipLine()
		case '[':
			s.pos++
			if s.peek() == '[' {
				s.pos++
			}
			if key, ok := s.key(']'); ok {
				table = key
				record(table)
			}
			s.skipLine()
		default:
			key, ok := s.key('=')
			if !ok {
				s.skipLine()
				continue
			}
			s.pos++ // '='
			record(append(slices.Clone(table), key...))
			s.skipValue()
		}
	}
	return has
}

// tomlScanner は、tomlHasTables が TOML の文書を読む位置である。
type tomlScanner struct {
	data []byte
	pos  int
}

func (s *tomlScanner) eof() bool { return s.pos >= len(s.data) }

func (s *tomlScanner) peek() byte {
	if s.eof() {
		return 0
	}
	return s.data[s.pos]
}

func (s *tomlScanner) skipSpace() {
	for !s.eof() && (s.peek() == ' ' || s.peek() == '\t') {
		s.pos++
	}
}

// skipLine は、行の終わり（改行の後）まで進む。
func (s *tomlScanner) skipLine() {
	for !s.eof() && s.peek() != '\n' {
		s.pos++
	}
	if !s.eof() {
		s.pos++
	}
}

// key は、"." で区切った鍵を、終わりの文字 end の手前まで読む。end の上で止まる。
// 鍵の部品は、裸の鍵（英数字、_、-）か、"…" か '…' である。読めなければ ok は false である。
func (s *tomlScanner) key(end byte) (key []string, ok bool) {
	for {
		s.skipSpace()
		var part string
		switch c := s.peek(); c {
		case '"', '\'':
			p, ok := s.quoted(c)
			if !ok {
				return nil, false
			}
			part = p
		default:
			start := s.pos
			for !s.eof() && isBareKeyByte(s.peek()) {
				s.pos++
			}
			if s.pos == start {
				return nil, false
			}
			part = string(s.data[start:s.pos])
		}
		key = append(key, part)
		s.skipSpace()
		switch s.peek() {
		case '.':
			s.pos++
		case end:
			return key, true
		default:
			return nil, false
		}
	}
}

func isBareKeyByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// quoted は、引用符 q で始まる 1 行の文字列を読み、中身を返す。"…" の \ の後の 1 文字は飛ばす（中身にはそのまま残す）。
func (s *tomlScanner) quoted(q byte) (string, bool) {
	s.pos++
	start := s.pos
	for !s.eof() {
		c := s.peek()
		if c == '\n' {
			return "", false
		}
		if c == '\\' && q == '"' {
			s.pos += 2
			continue
		}
		if c == q {
			v := string(s.data[start:s.pos])
			s.pos++
			return v, true
		}
		s.pos++
	}
	return "", false
}

// skipValue は、鍵と値の行の値を読み飛ばし、値の後の行の終わりまで進む。
// 配列とインラインの表の入れ子の中と、複数行の文字列の中の改行では止まらない。
func (s *tomlScanner) skipValue() {
	depth := 0
	for !s.eof() {
		switch c := s.peek(); c {
		case '\n':
			s.pos++
			if depth == 0 {
				return
			}
		case '#':
			for !s.eof() && s.peek() != '\n' {
				s.pos++
			}
		case '[', '{':
			depth++
			s.pos++
		case ']', '}':
			depth = max(depth-1, 0)
			s.pos++
		case '"', '\'':
			s.skipString(c)
		default:
			s.pos++
		}
	}
}

// skipString は、引用符 q で始まる文字列（引用符を 3 つ並べて囲む複数行の文字列を含む）を読み飛ばす。
// 1 行の文字列が行の中で閉じなければ、改行の手前で止まる。
func (s *tomlScanner) skipString(q byte) {
	delim := []byte{q, q, q}
	if len(s.data)-s.pos >= 3 && string(s.data[s.pos:s.pos+3]) == string(delim) {
		s.pos += 3
		for !s.eof() {
			if s.peek() == '\\' && q == '"' {
				s.pos += 2
				continue
			}
			if len(s.data)-s.pos >= 3 && string(s.data[s.pos:s.pos+3]) == string(delim) {
				s.pos += 3
				// 閉じの引用符の後に、引用符を 2 つまで続けて中身に含められる（"""a""""" など）。
				for i := 0; i < 2 && s.peek() == q; i++ {
					s.pos++
				}
				return
			}
			s.pos++
		}
		return
	}
	s.pos++
	for !s.eof() {
		c := s.peek()
		if c == '\n' {
			return
		}
		s.pos++
		if c == '\\' && q == '"' {
			s.pos++
		} else if c == q {
			return
		}
	}
}

// version は、npm のパッケージの版（semver）である。build の部分（+ の後ろ）は持たない。
type version struct {
	nums [3]int
	// pre は、prerelease の部分（- の後ろ）を . で区切ったものである。無ければ nil である。
	pre []string
}

// parseVersion は、"7.0.2"、"7.0.0-dev.20250101"、"v7" のような版を読む。
// 先頭の v は飛ばし、省いた部分（"7" の minor と patch）は 0 にする。+ の後ろは捨てる。
func parseVersion(s string) (version, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	var v version
	core := s
	if i := strings.IndexByte(s, '-'); i >= 0 {
		core = s[:i]
		v.pre = strings.Split(s[i+1:], ".")
		if slices.Contains(v.pre, "") {
			return version{}, fmt.Errorf("invalid version %q", s)
		}
	}
	parts := strings.Split(core, ".")
	if len(parts) > 3 {
		return version{}, fmt.Errorf("invalid version %q", s)
	}
	for i, p := range parts {
		if p == "" || strings.Trim(p, "0123456789") != "" {
			return version{}, fmt.Errorf("invalid version %q", s)
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return version{}, fmt.Errorf("invalid version %q", s)
		}
		v.nums[i] = n
	}
	return v, nil
}

// compare は、semver の優先の順で a と b を比べ、a が前なら負、同じなら 0、後なら正を返す。
// prerelease のある版は、同じ番号の prerelease の無い版より前である（7.0.0-dev < 7.0.0）。
// prerelease どうしは、. で区切った部品ごとに、数だけの部品は数として、それ以外は文字列として比べる。
func (a version) compare(b version) int {
	for i := range a.nums {
		if a.nums[i] != b.nums[i] {
			return a.nums[i] - b.nums[i]
		}
	}
	switch {
	case a.pre == nil && b.pre == nil:
		return 0
	case a.pre == nil:
		return 1
	case b.pre == nil:
		return -1
	}
	for i := 0; i < len(a.pre) && i < len(b.pre); i++ {
		x, xerr := strconv.Atoi(a.pre[i])
		y, yerr := strconv.Atoi(b.pre[i])
		switch {
		case xerr == nil && yerr == nil:
			if x != y {
				return x - y
			}
		case xerr == nil:
			return -1
		case yerr == nil:
			return 1
		default:
			if c := strings.Compare(a.pre[i], b.pre[i]); c != 0 {
				return c
			}
		}
	}
	return len(a.pre) - len(b.pre)
}

// comparator は、版の範囲の 1 つの比較（">=7" など）である。
type comparator struct {
	op string
	v  version
}

// rangeOps は、版の範囲の比較の演算子である。前の方から先に当てる（">=" を ">" より先に）。
var rangeOps = []string{">=", "<=", ">", "<", "="}

// versionRange は、版の範囲である。外側の並びは「または」、内側の並びは「かつ」である。
type versionRange [][]comparator

// parseVersionRange は、版の範囲を読む。
// 比較は、演算子（>=、>、<=、<、=）と版を書いたもの（">=7"。間に空白を置いた ">= 7" も読む）で、演算子を省くと = である。
// 空白で区切って並べた比較はすべてに合うとき（">=5 <7"）、|| で区切った並びはどれかに合うとき（"<5 || >=7"）に範囲に入る。
// npm の ^、~、x の書き方は読まない。版の省いた部分は 0 なので、"<7" は 7.0.0-dev を含み、">=7" は含まない（semver の順）。
func parseVersionRange(s string) (versionRange, error) {
	if strings.TrimSpace(s) == "" {
		return nil, errors.New("版の範囲が空である")
	}
	var r versionRange
	for alt := range strings.SplitSeq(s, "||") {
		fields := strings.Fields(alt)
		if len(fields) == 0 {
			return nil, fmt.Errorf("版の範囲 %q に空の選択肢がある", s)
		}
		// 演算子だけのフィールド（">= 7" の ">="）は、次のフィールドとつなぐ（npm の範囲と同じく、間の空白を許す）。
		for i := 0; i < len(fields)-1; i++ {
			if slices.Contains(rangeOps, fields[i]) {
				fields = slices.Replace(fields, i, i+2, fields[i]+fields[i+1])
			}
		}
		var all []comparator
		for _, f := range fields {
			op := ""
			for _, o := range rangeOps {
				if strings.HasPrefix(f, o) {
					op = o
					break
				}
			}
			v, err := parseVersion(strings.TrimPrefix(f, op))
			if err != nil {
				return nil, fmt.Errorf("版の範囲 %q の %q を読めない（>=7 のように、演算子と数の版で書く）", s, f)
			}
			if op == "" {
				op = "="
			}
			all = append(all, comparator{op: op, v: v})
		}
		r = append(r, all)
	}
	return r, nil
}

// contains は、版 v が範囲に入るかを返す。
func (r versionRange) contains(v version) bool {
	for _, all := range r {
		ok := true
		for _, c := range all {
			d := v.compare(c.v)
			switch c.op {
			case ">=":
				ok = ok && d >= 0
			case ">":
				ok = ok && d > 0
			case "<=":
				ok = ok && d <= 0
			case "<":
				ok = ok && d < 0
			default:
				ok = ok && d == 0
			}
		}
		if ok {
			return true
		}
	}
	return false
}
