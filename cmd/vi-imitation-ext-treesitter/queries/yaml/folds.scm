; 折りたたみのクエリ（foldquery.go、FR-511）。このリポジトリで書いたものである。
; tree-sitter-yaml v0.7.2 のノードの名前に合わせた。

; 鍵と、字下げした中身（入れ子の対、並び、複数行の文字列）
(block_mapping_pair) @fold

; 並びの項目（"- " から次の項目の手前まで）
(block_sequence_item) @fold
