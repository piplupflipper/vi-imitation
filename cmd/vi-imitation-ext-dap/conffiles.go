package main

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tailscale/hujson"

	"github.com/piplupflipper/vi-imitation/ext/expand"
)

// この節は、構成のファイル（設定の configurationFiles に書いたパスのファイル）の読み方である（基本設計 6.4 の「#722 の構成のファイル」。FR-445）。
//
// 構成のファイルは、設定の configurations と同じ形の構成の一覧と、inputs を書いた JSONC のファイルである。
//
//	{
//	  "configurations": {
//	    "python": [{
//	      "name": "サービスを起動", "type": "python", "request": "launch", "module": "my_service", "console": "internalConsole",
//	      "resolveCommand": { "command": ["my-debug-tool", "resolve"] }
//	    }]
//	  },
//	  "inputs": [{ "id": "port", "type": "promptString", "default": "8000" }]
//	}
//
// 読んだ構成は利用者の設定の構成として扱い、resolveCommand を書ける（FR-282）。
// adapters は書けない（アダプターの起動の方法は、設定の adapters だけが決める）。
// パスは利用者の設定（本体の設定ファイル）にだけ書け、.vscode/launch.json と構成のファイルの中からは足せない
// （構成のファイルの最上位には configurations と inputs しか書けない）。

// configFileUserHome は、構成のファイルのパスの先頭に書けるホームディレクトリの変数である。
const configFileUserHome = "${userHome}"

// configFileKeys は、構成のファイルの最上位に書ける項目である。
var configFileKeys = []string{"configurations", "inputs"}

// configFileError は、構成のファイルが読めない、JSONC として不正、形が違うときに、知らせる文の頭に置く文である。
const configFileError = "構成のファイルを読めない（そのファイルの構成を候補に出さない）"

// parseConfigurationFiles は、設定の configurationFiles の値 raw（文字列の配列）を読み、書いたままのパスの列を返す（checkConfigFilePath）。
//
// req: FR-445
func parseConfigurationFiles(raw any) ([]string, error) {
	arr, ok := raw.([]any)
	if !ok {
		return nil, errors.New("configurationFiles is not an array")
	}
	out := make([]string, 0, len(arr))
	for i, x := range arr {
		p, ok := x.(string)
		if !ok {
			return nil, fmt.Errorf("configurationFiles[%d] is not a string", i)
		}
		if err := checkConfigFilePath(p); err != nil {
			return nil, fmt.Errorf("configurationFiles[%d]: %w", i, err)
		}
		out = append(out, p)
	}
	return out, nil
}

// checkConfigFilePath は、構成のファイルのパス p が、絶対パスか、~/ か ${userHome}/ で始まるかを確かめる。
// 相対パスと、先頭の ${userHome} のほかの ${…} は誤りにする。
//
// 相対パスを受けないのは、拡張機能が本体の設定ファイルの置き場を受け取らない（initialize の settings は値だけ）ため、
// 基準にできるのがワークスペースか作業ディレクトリになり、リポジトリの中のファイルが読まれて、
// その resolveCommand のコマンドが動きうるためである（#722 の安全の求め）。
// ほかの変数（${env:…} など）を受けないのは、展開できずに文字のまま読むと、無いファイルとして黙って読み飛ばすことになるためである。
func checkConfigFilePath(p string) error {
	rest := p
	switch {
	case strings.HasPrefix(p, "~/"):
		rest = p[len("~/"):]
	case strings.HasPrefix(p, configFileUserHome+"/"):
		rest = p[len(configFileUserHome)+1:]
	case filepath.IsAbs(p):
	default:
		return fmt.Errorf("%q is not an absolute path (write an absolute path, or start it with ~/ or ${userHome}/)", p)
	}
	if strings.Contains(rest, "${") {
		return fmt.Errorf("%q: only ${userHome} at the start can be used as a variable", p)
	}
	return nil
}

// expandConfigFilePath は、構成のファイルのパス p（checkConfigFilePath を通ったもの）の先頭の ~/ と ${userHome}/ を、
// ホームディレクトリにした絶対パスを返す。
func expandConfigFilePath(p string) (string, error) {
	var rest string
	switch {
	case strings.HasPrefix(p, "~/"):
		rest = p[len("~/"):]
	case strings.HasPrefix(p, configFileUserHome+"/"):
		rest = p[len(configFileUserHome)+1:]
	default:
		return filepath.Clean(p), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, rest), nil
}

// configFile は、読んだ構成のファイル 1 つである。
type configFile struct {
	// configurations は、ファイルの種類から、構成の列への対応である（設定の configurations と同じ形）。
	configurations map[string][]map[string]any
	// written は、configurations と同じ並びの、構成ごとの利用者に聞く変数の書かれた順である（writtenVars）。
	written map[string][][]expand.Var
	// inputs は、そのファイルの ${input:ID} の問いの表である。利用者のファイルなので split（FR-307）を書ける。
	inputs inputTable
}

// readConfigFile は、path の構成のファイルを JSONC として読む（hujson で JSON に直してから UseNumber で読む）。
// ファイルが無ければ（壊れた symlink を含む）nil と nil を返す。symlink はたどって読む。
// 読めない、JSONC として不正、最上位がオブジェクトでない、configurations と inputs のほかの項目がある、
// configurations と inputs の形が違うときは誤りを返す。
//
// req: FR-445
func readConfigFile(path string) (*configFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	std, err := hujson.Standardize(data)
	if err != nil {
		return nil, fmt.Errorf("JSONC として不正: %w", err)
	}
	v, err := decodeJSON(std)
	if err != nil {
		return nil, fmt.Errorf("JSONC として不正: %w", err)
	}
	top, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("最上位がオブジェクトでない")
	}
	for _, k := range slices.Sorted(maps.Keys(top)) {
		switch {
		case k == "adapters":
			return nil, errors.New("adapters は書けない（アダプターの起動の方法は、設定の adapters だけが決める）")
		case !slices.Contains(configFileKeys, k):
			return nil, fmt.Errorf("知らない項目 %s がある（configurations と inputs だけを書ける）", k)
		}
	}
	cf := &configFile{configurations: map[string][]map[string]any{}}
	if raw, ok := top["configurations"]; ok {
		if cf.configurations, err = parseConfigurations(raw); err != nil {
			return nil, err
		}
	}
	if cf.inputs, err = parseInputs(top["inputs"], true); err != nil {
		return nil, err
	}
	cf.written = configurationsWritten(std)
	return cf, nil
}

// candidates は、構成のファイルのうち、ファイルの種類 fileType の構成を、書いた順に候補にする。source は設定に書いたままのパスである。
func (cf *configFile) candidates(source, fileType string) []candidate {
	var out []candidate
	for i, c := range cf.configurations[fileType] {
		name, _ := c["name"].(string)
		var w []expand.Var
		if ws := cf.written[fileType]; i < len(ws) {
			w = ws[i]
		}
		out = append(out, candidate{name: name, source: source, config: c, inputs: cf.inputs, written: w})
	}
	return out
}

// fileCandidates は、構成のファイル paths（設定に書いたままのパス）を書いた順に読み直し、ファイルの種類 fileType の構成を候補にする。
// 無いファイルは、誤りにせず読み飛ばす（同じ設定ファイルを、そのファイルが無い機械でも使うため）。
// 読めない、JSONC として不正、形が違うファイルは、そのファイルの構成を候補に出さず、ファイルごとの理由を problems に返す。
//
// req: FR-445
func (d *debugger) fileCandidates(paths []string, fileType string) (out []candidate, problems []string) {
	for _, p := range paths {
		path, err := expandConfigFilePath(p)
		if err == nil {
			var cf *configFile
			cf, err = readConfigFile(path)
			if err == nil && cf == nil {
				d.logf("configuration file %s: not found, skipped", path)
				continue
			}
			if err == nil {
				out = append(out, cf.candidates(p, fileType)...)
				continue
			}
		}
		problems = append(problems, fmt.Sprintf("%s: %v", p, err))
	}
	return out, problems
}
