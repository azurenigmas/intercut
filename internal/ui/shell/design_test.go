package shell

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestSharedNoticeStyles(t *testing.T) {
	for _, name := range []string{"import.go", "program_monitor.go", "../components/controls.go"} {
		data, err := os.ReadFile(name)
		if err != nil || !strings.Contains(string(data), "NoticePanel(") || !strings.Contains(string(data), "NoticeTitle(") {
			t.Fatalf("%s: shared notification surface and title required", name)
		}
	}
	for _, name := range []string{"accounts.go", "scan.go", "updater.go"} {
		data, err := os.ReadFile(name)
		if err != nil || !strings.Contains(string(data), "components.DialogTitle(") {
			t.Fatalf("%s: use shared dialog title", name)
		}
	}
}
func TestDesignBoundaries(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	forbidden := regexp.MustCompile(`ui\.(Spring\(|Transition\{|SpringOptions\{|NewTimeline\(|ButtonBase\()|theme\.Resolve\(|s\.(Hex\(|RGBA\(|FontSize\([0-9]|Radius\([0-9])`)
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if m := forbidden.Find(src); m != nil {
			t.Errorf("%s: use shared theme, components or motion for %s", name, m)
		}
		fs := token.NewFileSet()
		file, err := parser.ParseFile(fs, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			count := 0
			for call != nil {
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Style" {
					break
				}
				for _, a := range call.Args {
					if inner, ok := a.(*ast.CallExpr); ok {
						if method, ok := inner.Fun.(*ast.SelectorExpr); ok && method.Sel.Name == "Animate" {
							count++
						}
					}
				}
				call, _ = sel.X.(*ast.CallExpr)
			}
			if count > 1 {
				t.Errorf("%v: multiple transitions overwrite one another", fs.Position(n.Pos()))
			}
			return true
		})
	}
}
