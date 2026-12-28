; 折りたたみのクエリ（foldquery.go、FR-511）。このリポジトリで書いたものである。
; camdencheek/tree-sitter-dockerfile v0.2.0 のノードの名前に合わせた。

; 行末の \ かヒアドキュメントで、複数行に書いた命令
[
  (add_instruction)
  (arg_instruction)
  (cmd_instruction)
  (copy_instruction)
  (entrypoint_instruction)
  (env_instruction)
  (expose_instruction)
  (from_instruction)
  (healthcheck_instruction)
  (label_instruction)
  (onbuild_instruction)
  (run_instruction)
  (shell_instruction)
  (user_instruction)
  (volume_instruction)
  (workdir_instruction)
] @fold
