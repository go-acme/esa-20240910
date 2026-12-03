// Command transform converts the methods of the struct `Client` (declared in the loaded package)
// into functions that take the client as a parameter.
//
//	func (client *Client) Foo(a string) ...                -> func Foo(client *Client, a string) ...
//	func (client *Client) Foo(ctx context.Context, a int)  -> func Foo(ctx context.Context, client *Client, a int)
//	client.Foo(a)                                          -> Foo(client, a)
//
// Only the methods declared on the type `Client` of the loaded package are modified.
// Promoted methods (from embedded structs) and methods of other types are never touched.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/ast"
	"go/format"
	"go/token"
	"go/types"
	"log/slog"
	"os"
	"strings"

	"golang.org/x/tools/go/packages"
)

const defaultTypeName = "Client"

func main() {
	dir := flag.String("dir", ".", "Module root directory.")
	pattern := flag.String("pkg", "./client", "Package to transform.")
	typeName := flag.String("type", defaultTypeName, "Name of the struct whose methods are converted.")
	keep := flag.String("keep", "Init", "Comma-separated list of methods that must stay methods.")

	flag.Parse()

	err := run(*dir, *pattern, *typeName, splitList(*keep))
	if err != nil {
		slog.Error("transform", slog.Any("error", err))
		os.Exit(1)
	}
}

func splitList(s string) map[string]bool {
	result := make(map[string]bool)

	for v := range strings.SplitSeq(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			result[v] = true
		}
	}

	return result
}

func run(dir, pattern, typeName string, keep map[string]bool) error {
	cfg := &packages.Config{
		Dir:  dir,
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo,
	}

	pkgs, err := packages.Load(cfg, pattern)
	if err != nil {
		return err
	}

	if len(pkgs) != 1 {
		return fmt.Errorf("expected exactly 1 package for %q, got %d", pattern, len(pkgs))
	}

	pkg := pkgs[0]

	if len(pkg.Errors) > 0 {
		for _, e := range pkg.Errors {
			slog.Error("package", slog.Any("error", e))
		}

		return fmt.Errorf("package %s has errors", pkg.PkgPath)
	}

	clientObj, ok := pkg.Types.Scope().Lookup(typeName).(*types.TypeName)
	if !ok {
		return fmt.Errorf("type %s not found in package %s", typeName, pkg.PkgPath)
	}

	methods, err := collectMethods(pkg, clientObj, keep)
	if err != nil {
		return err
	}

	if len(methods) == 0 {
		return fmt.Errorf("no method to convert for type %s", typeName)
	}

	var count int

	for _, file := range pkg.Syntax {
		changed, err := transformFile(pkg, file, methods)
		if err != nil {
			return err
		}

		if !changed {
			continue
		}

		count++

		err = writeFile(pkg.Fset, file)
		if err != nil {
			return err
		}
	}

	fmt.Printf("transform: %d method(s) converted in %d file(s)\n", len(methods), count)

	return nil
}

// methodInfo describes a method to convert.
type methodInfo struct {
	// insertAt is the position of the new client parameter: 1 when the first parameter is a context.Context, 0 otherwise.
	insertAt int
	// pointer is true when the receiver is a pointer.
	pointer bool
}

// collectMethods finds the methods declared on the given type, in the package.
func collectMethods(pkg *packages.Package, clientObj *types.TypeName, keep map[string]bool) (map[*types.Func]methodInfo, error) {
	methods := make(map[*types.Func]methodInfo)

	for _, file := range pkg.Syntax {
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Recv == nil {
				continue
			}

			fn, ok := pkg.TypesInfo.Defs[fd.Name].(*types.Func)
			if !ok {
				continue
			}

			sig := fn.Type().(*types.Signature)

			recvType, isPtr := derefType(sig.Recv().Type())

			named, ok := recvType.(*types.Named)
			if !ok || named.Obj() != clientObj || keep[fn.Name()] {
				continue
			}

			if len(fd.Recv.List) != 1 {
				return nil, fmt.Errorf("%s: unexpected receiver list", pkg.Fset.Position(fd.Pos()))
			}

			if fn.Name() == "_" || pkg.Types.Scope().Lookup(fn.Name()) != nil {
				return nil, fmt.Errorf("%s: cannot convert %s: name conflicts with an existing package-level identifier",
					pkg.Fset.Position(fd.Pos()), fn.Name())
			}

			info := methodInfo{pointer: isPtr}

			if sig.Params().Len() > 0 && isContext(sig.Params().At(0).Type()) {
				info.insertAt = 1

				if len(fd.Type.Params.List[0].Names) != 1 {
					return nil, fmt.Errorf("%s: grouped context parameter is not supported", pkg.Fset.Position(fd.Pos()))
				}
			}

			methods[fn] = info
		}
	}

	return methods, nil
}

func derefType(t types.Type) (types.Type, bool) {
	if p, ok := t.(*types.Pointer); ok {
		return p.Elem(), true
	}

	return t, false
}

func isContext(t types.Type) bool {
	named, ok := t.(*types.Named)
	if !ok {
		return false
	}

	obj := named.Obj()

	return obj.Pkg() != nil && obj.Pkg().Path() == "context" && obj.Name() == "Context"
}

func transformFile(pkg *packages.Package, file *ast.File, methods map[*types.Func]methodInfo) (bool, error) {
	var (
		changed bool
		errs    []error
	)

	// Declarations.
	for _, decl := range file.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Recv == nil {
			continue
		}

		fn, ok := pkg.TypesInfo.Defs[fd.Name].(*types.Func)
		if !ok {
			continue
		}

		info, ok := methods[fn]
		if !ok {
			continue
		}

		field := fd.Recv.List[0]

		name := ast.NewIdent("_")
		if len(field.Names) == 1 {
			name = field.Names[0]
		}

		param := &ast.Field{Names: []*ast.Ident{name}, Type: field.Type}

		fd.Type.Params.List = insert(fd.Type.Params.List, info.insertAt, param)
		fd.Recv = nil

		changed = true
	}

	// Calls.
	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.CallExpr:
			sel, ok := node.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}

			_, info, ok := lookupMethod(pkg, sel, methods)
			if !ok || pkg.TypesInfo.Selections[sel].Kind() != types.MethodVal {
				return true
			}

			node.Fun = ast.NewIdent(sel.Sel.Name)
			node.Args = insert(node.Args, info.insertAt, adaptReceiver(pkg, sel.X, info))

			changed = true

		case *ast.SelectorExpr:
			// Any remaining reference is not a direct call: method value or method expression.
			if fn, _, ok := lookupMethod(pkg, node, methods); ok {
				errs = append(errs, fmt.Errorf("%s: %s is not directly called (method value or expression)", pkg.Fset.Position(node.Pos()), fn.Name()))
			}
		}

		return true
	})

	if len(errs) > 0 {
		return false, errs[0]
	}

	return changed, nil
}

func insert[T any](list []T, index int, item T) []T {
	result := make([]T, 0, len(list)+1)

	result = append(result, list[:index]...)
	result = append(result, item)

	return append(result, list[index:]...)
}

// lookupMethod returns the method referenced by the selector when it is one of the methods to convert.
func lookupMethod(pkg *packages.Package, sel *ast.SelectorExpr, methods map[*types.Func]methodInfo) (*types.Func, methodInfo, bool) {
	selection, ok := pkg.TypesInfo.Selections[sel]
	if !ok {
		return nil, methodInfo{}, false
	}

	fn, ok := selection.Obj().(*types.Func)
	if !ok {
		return nil, methodInfo{}, false
	}

	info, ok := methods[fn]

	return fn, info, ok
}

// adaptReceiver adds the implicit address-of/dereference of the original method call when needed.
func adaptReceiver(pkg *packages.Package, x ast.Expr, info methodInfo) ast.Expr {
	_, isPtr := derefType(pkg.TypesInfo.TypeOf(x))

	switch {
	case info.pointer && !isPtr:
		return &ast.UnaryExpr{Op: token.AND, X: x}
	case !info.pointer && isPtr:
		return &ast.StarExpr{X: x}
	default:
		return x
	}
}

func writeFile(fset *token.FileSet, file *ast.File) error {
	var buf bytes.Buffer

	err := format.Node(&buf, fset, file)
	if err != nil {
		return err
	}

	filename := fset.File(file.Pos()).Name()

	return os.WriteFile(filename, buf.Bytes(), 0o644)
}
