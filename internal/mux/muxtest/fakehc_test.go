package muxtest

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestMain は、このテストの実行ファイルが偽の hc として起動されたら、偽の hc として動いて終わる（RunIfHC）。
func TestMain(m *testing.M) {
	RunIfHC()
	os.Exit(m.Run())
}

// 偽の hc が状態を書き戻す途中で SIGKILL されても、状態は前のまま読め、次の呼び出しも通る（#479）。
// 本体は、ctx が終わった hc を SIGKILL で止める（最初の 1 行が遅い hc events など）。状態のファイルを直に書き直していたときは、
// 切り詰めた後に殺されると空のファイルが残り、次の hc label が「unexpected end of JSON input」で失敗した（CI の TestTerminalPopupHerdrApp）。
func TestKilledWhileWriting(t *testing.T) {
	h := Install(t)
	h.SetLabels(t, "t1", map[string]string{"a": "1"})
	for _, args := range [][]string{{"label", "t1", "b=2"}, {"events", "--json", "--terminal", "t1"}, {"get", "t1", "--json"}} {
		marker := filepath.Join(t.TempDir(), "stalled")
		cmd := exec.Command(filepath.Join(h.BinDir, "hc"), args...) //nolint:gosec // テストの偽の hc
		cmd.Env = append(os.Environ(), EnvStall+"="+marker)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			if _, err := os.Stat(marker); err == nil {
				break
			}
			if time.Now().After(deadline) {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				t.Fatalf("hc %v が書き戻しの途中で止まらない", args)
			}
			time.Sleep(5 * time.Millisecond)
		}
		if err := cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		_ = cmd.Wait()

		// 状態は前のまま読める（Labels は読めなければ t.Fatal にする）。
		if got := h.Labels(t, "t1"); got["a"] != "1" || got["b"] != "" {
			t.Errorf("hc %v を書き戻しの途中で殺した後のラベル = %v, want a=1 だけ", args, got)
		}
		// 次の呼び出しも通る。
		out, err := exec.Command(filepath.Join(h.BinDir, "hc"), "label", "t1", "c=3").CombinedOutput() //nolint:gosec // テストの偽の hc
		if err != nil {
			t.Fatalf("hc %v を殺した後の hc label = %v\n%s", args, err, out)
		}
	}
}
