package app_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestLayerDependencies 防止业务层重新依赖具体存储或 HTTP 框架；组装层不受此限制。
func TestLayerDependencies(t *testing.T) {
	const module = "github.com/hylzz/long-gateway/internal/"
	rules := map[string][]string{
		"domain":                              {module + "app", module + "application", module + "infrastructure", module + "interfaces", "github.com/hylzz/long-gateway/config"},
		"application":                         {module + "app", module + "infrastructure", module + "interfaces", "github.com/hylzz/long-gateway/config"},
		"infrastructure":                      {module + "app", module + "application", module + "interfaces"},
		"interfaces":                          {module + "app", module + "infrastructure"},
		"infrastructure/persistence/postgres": {module + "infrastructure/auth"},
	}
	for layer, forbidden := range rules {
		t.Run(layer, func(t *testing.T) {
			err := filepath.WalkDir(filepath.Join("..", layer), func(path string, entry fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
					return nil
				}
				file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
				if err != nil {
					return err
				}
				for _, imported := range file.Imports {
					name, err := strconv.Unquote(imported.Path.Value)
					if err != nil {
						return err
					}
					for _, prefix := range forbidden {
						if name == prefix || strings.HasPrefix(name, prefix+"/") {
							t.Errorf("%s imports forbidden dependency %s", path, name)
						}
					}
					// 核心层只允许标准库、本层/领域包与已有的纯 UUID 值库；不能新增框架依赖。
					if layer == "domain" || layer == "application" {
						external := strings.Contains(strings.Split(name, "/")[0], ".")
						core := strings.HasPrefix(name, module+"domain/") ||
							layer == "application" && strings.HasPrefix(name, module+"application/")
						if external && !core && name != "github.com/google/uuid" {
							t.Errorf("%s imports non-core dependency %s", path, name)
						}
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
