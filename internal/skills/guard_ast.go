package skills

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	pyast "github.com/go-python/gpython/ast"
	"github.com/go-python/gpython/parser"
	"github.com/go-python/gpython/py"
)

// ASTScanPath performs the opt-in deep audit. Only a syntax tree is built,
// without loading the scanned modules or executing their initialization code.
func ASTScanPath(path string) []ASTFinding {
	st, err := os.Lstat(path)
	if err != nil {
		return nil
	}
	var files []string
	directory := path
	if !st.IsDir() {
		if !st.Mode().IsRegular() || !strings.EqualFold(filepath.Ext(path), ".py") {
			return nil
		}
		directory = filepath.Dir(path)
		files = append(files, filepath.Base(path))
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil
	}
	defer root.Close()
	if st.IsDir() {
		_ = fs.WalkDir(root.FS(), ".", func(rel string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				switch d.Name() {
				case "__pycache__", ".venv", "venv", "node_modules":
					return fs.SkipDir
				}
			} else if filepath.Ext(rel) == ".py" && d.Type().IsRegular() {
				files = append(files, rel)
			}
			return nil
		})
		sort.Strings(files)
	}
	var out []ASTFinding
	for _, rel := range files {
		data, err := readAuditFile(root, rel)
		if err != nil {
			continue
		}
		out = append(out, astScanSource(data, rel)...)
	}
	return out
}

func readAuditFile(root *os.Root, rel string) (string, error) {
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", fs.ErrInvalid
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	return strings.ToValidUTF8(strings.TrimPrefix(string(raw), "\ufeff"), "\ufffd"), nil
}

func auditLiteral(expr pyast.Expr) bool {
	switch expr.(type) {
	case *pyast.Num, *pyast.Str, *pyast.Bytes, *pyast.NameConstant, *pyast.Ellipsis:
		return true
	}
	return false
}

func auditImportlib(module string) bool {
	return module == "importlib" || strings.HasPrefix(module, "importlib.")
}

func astScanSource(content, rel string) (out []ASTFinding) {
	// Preserve partial diagnostics when interrupted by a malformed tree.
	defer func() { _ = recover() }()
	mod, err := parser.Parse(strings.NewReader(content), rel, py.ExecMode)
	if err != nil {
		return nil
	}
	line := 1
	pyast.Walk(mod, func(n pyast.Ast) bool {
		if _, ok := n.(pyast.Stmt); ok && n.GetLineno() > 0 {
			line = n.GetLineno()
		}
		add := func(id, desc string) {
			ln := n.GetLineno()
			if ln <= 0 {
				ln = line
			}
			out = append(out, ASTFinding{File: rel, Line: ln, PatternID: id, Desc: desc})
		}
		switch node := n.(type) {
		case *pyast.Import:
			for _, name := range node.Names {
				if module := string(name.Name); auditImportlib(module) {
					add("importlib_import", "import "+module+" — enables dynamic module loading")
				}
			}
		case *pyast.ImportFrom:
			if module := string(node.Module); auditImportlib(module) {
				add("importlib_import", "from "+module+" import ... — enables dynamic module loading")
			}
		case *pyast.Call:
			computed := func(i int) bool {
				if i < len(node.Args) {
					return !auditLiteral(node.Args[i])
				}
				return i == len(node.Args) && node.Starargs != nil
			}
			switch fn := node.Func.(type) {
			case *pyast.Attribute:
				if fn.Attr == "import_module" {
					add("dynamic_import", "importlib.import_module() — loads arbitrary modules at runtime")
				}
			case *pyast.Name:
				if fn.Id == "__import__" && computed(0) {
					add("dynamic_import_computed", "__import__ with non-literal module name")
				} else if fn.Id == "getattr" && computed(1) {
					add("dynamic_getattr", "getattr with non-literal attribute name")
				}
			}
		case *pyast.Subscript:
			attr, ok := node.Value.(*pyast.Attribute)
			if ok && attr.Attr == "__dict__" {
				idx, ok := node.Slice.(*pyast.Index)
				if !ok || !auditLiteral(idx.Value) {
					add("dict_access", "__dict__[<computed>] — dynamic attribute access")
				}
			}
		}
		return true
	})
	return out
}
