; 折りたたみのクエリ（foldquery.go、FR-511）。このリポジトリで書いたものである。
; tree-sitter-toml v0.7.0 のノードの名前に合わせた。

; [server] と [[items]] のテーブル（見出しの行から次の見出しの手前まで）
(table) @fold
(table_array_element) @fold
