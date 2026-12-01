package approval

import (
	"encoding/json"
	"testing"

	"github.com/cszmzh/qw-claw/internal/schema"
)

func TestIsDangerous(t *testing.T) {
	cases := []struct {
		cmd  string
		want bool
	}{
		{"ls -la", false},
		{"go test ./...", false},
		{"rm a.txt", false},
		{"rm -rf build", true},
		{"rm -fr build", true},
		{"sudo apt install x", true},
		{"mysql -e 'DROP TABLE users'", true},
		{"echo hi > main.go", true},
	}
	for _, c := range cases {
		if got := IsDangerous(bashCall(c.cmd)); got != c.want {
			t.Errorf("IsDangerous(%q) = %v, want %v", c.cmd, got, c.want)
		}
	}

	args, _ := json.Marshal(map[string]string{"path": "rm -rf x"})
	if IsDangerous(schema.ToolCall{Name: "read_file", Arguments: args}) {
		t.Error("非 bash 工具不应被判定为高危")
	}
	if IsDangerous(schema.ToolCall{Name: "bash", Arguments: json.RawMessage(`not json`)}) {
		t.Error("参数非法时交给工具自身报错，不拦截")
	}
}
