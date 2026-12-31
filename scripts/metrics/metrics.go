package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"slices"
	"strconv"
	"strings"
)

type rule struct {
	label string
	limit int
}

var (
	fileLines  = rule{"Lines in a file", 500}
	functions  = rule{"Functions in a file", 20}
	funcLines  = rule{"Lines in a function", 50}
	parameters = rule{"Parameters", 5}
	results    = rule{"Results", 3}
	nesting    = rule{"Nesting", 3}
	complexity = rule{"Cyclomatic complexity", 10}
)

type target struct {
	path, name string
	rule
}

type violation struct {
	target
	line, value int
}

type source struct {
	path   string
	files  *token.FileSet
	issues []violation
}

func (s *source) check(name string, line int, r rule, value int) {
	if value <= r.limit {
		return
	}
	if (r == fileLines || r == funcLines) && strings.HasSuffix(s.path, "_test.go") {
		return
	}
	s.issues = append(s.issues, violation{target{s.path, name, r}, line, value})
}

func analyze(path string, data []byte) ([]violation, error) {
	s := source{path: path, files: token.NewFileSet()}
	file, err := parser.ParseFile(s.files, path, data, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil || ast.IsGenerated(file) {
		return nil, err
	}
	s.check("", 1, fileLines, s.files.File(file.Pos()).LineCount())
	count := 0
	names := make(map[string]int)
	enclosing := make(map[ast.Node]string)
	ast.PreorderStack(file, nil, func(n ast.Node, parents []ast.Node) bool {
		switch f := n.(type) {
		case *ast.FuncDecl:
			count++
			name := f.Name.Name
			if f.Recv != nil {
				if f.Recv.NumFields() != 1 {
					err = fmt.Errorf("%s:%d: expected one method receiver", path, s.files.PositionFor(f.Pos(), false).Line)
					return false
				}
				name = receiverName(f.Recv.List[0].Type) + "." + name
			}
			enclosing[f] = unique(names, name)
			s.function(enclosing[f], f.Pos(), f.Type, f.Body)
		case *ast.FuncLit:
			name := literalName(enclosing, parents, f)
			enclosing[f] = unique(names, name)
			s.function(enclosing[f], f.Pos(), f.Type, f.Body)
		}
		return true
	})
	s.check("", 1, functions, count)
	return s.issues, err
}

func unique(counts map[string]int, name string) string {
	counts[name]++
	if counts[name] == 1 {
		return name
	}
	return name + "#" + strconv.Itoa(counts[name])
}

func literalName(enclosing map[ast.Node]string, parents []ast.Node, child ast.Node) string {
	name := "func"
	for i := len(parents) - 1; i >= 0; i-- {
		parent := parents[i]
		if prefix, ok := enclosing[parent]; ok {
			return prefix + "." + name
		}
		if expr, ok := child.(ast.Expr); ok {
			if kind, label := expressionLabel(parent, expr); label != "" && label != "_" {
				name = kind + "(" + label + ")." + name
			}
		}
		child = parent
	}
	return "package." + name
}

func exprString(expr ast.Expr) string {
	var text strings.Builder
	printer.Fprint(&text, token.NewFileSet(), expr)
	return text.String()
}

func receiverName(expr ast.Expr) string {
	expr = ast.Unparen(expr)
	if ptr, ok := expr.(*ast.StarExpr); ok {
		expr = ast.Unparen(ptr.X)
	}
	name, _, _ := strings.Cut(exprString(expr), "[")
	return name
}

func expressionLabel(parent ast.Node, expr ast.Expr) (kind, label string) {
	switch p := parent.(type) {
	case *ast.CallExpr:
		return "call", callName(p, expr)
	case *ast.AssignStmt:
		if i := slices.Index(p.Rhs, expr); i >= 0 && i < len(p.Lhs) {
			return "assign", exprString(p.Lhs[i])
		}
	case *ast.ValueSpec:
		if i := slices.Index(p.Values, expr); i >= 0 && i < len(p.Names) {
			return "assign", p.Names[i].Name
		}
	case *ast.KeyValueExpr:
		return "key", exprString(p.Key)
	}
	return "", ""
}

func callName(call *ast.CallExpr, expr ast.Expr) string {
	if call.Fun == expr {
		return ""
	}
	fun := ast.Unparen(call.Fun)
	name := exprString(fun)
	if sel, ok := fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Run" {
		if len(call.Args) == 2 && call.Args[1] == expr {
			return name + "(" + exprString(call.Args[0]) + ")"
		}
		if _, ptr := ast.Unparen(sel.X).(*ast.StarExpr); ptr && len(call.Args) == 3 && call.Args[2] == expr {
			return name + "(" + exprString(call.Args[0]) + ", " + exprString(call.Args[1]) + ")"
		}
	}
	return name + ".arg" + strconv.Itoa(slices.Index(call.Args, expr)+1)
}

func (s *source) function(name string, start token.Pos, sig *ast.FuncType, body *ast.BlockStmt) {
	if body == nil {
		return
	}
	line := s.files.PositionFor(start, false).Line
	s.check(name, line, parameters, sig.Params.NumFields())
	s.check(name, line, results, sig.Results.NumFields())
	s.check(name, line, funcLines, s.files.PositionFor(body.End(), false).Line-line+1)
	depth, cc := 0, 1
	ast.PreorderStack(body, nil, func(n ast.Node, parents []ast.Node) bool {
		if _, ok := n.(*ast.FuncLit); ok {
			return false
		}
		if decision(n) {
			cc++
		}
		if control(n) {
			depth = max(depth, controlDepth(n, parents))
		}
		return true
	})
	s.check(name, line, nesting, depth)
	s.check(name, line, complexity, cc)
}

func controlDepth(child ast.Node, parents []ast.Node) int {
	depth := 1
	for _, parent := range slices.Backward(parents) {
		if control(parent) && !isElseIf(parent, child) {
			depth++
		}
		child = parent
	}
	return depth
}

func isElseIf(parent, child ast.Node) bool {
	outer, ok := parent.(*ast.IfStmt)
	inner, isIf := child.(*ast.IfStmt)
	return ok && isIf && outer.Else == inner
}

func control(n ast.Node) bool {
	switch n.(type) {
	case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
		return true
	}
	return false
}

func decision(n ast.Node) bool {
	switch v := n.(type) {
	case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt:
		return true
	case *ast.CaseClause:
		return v.List != nil
	case *ast.CommClause:
		return v.Comm != nil
	case *ast.BinaryExpr:
		return v.Op == token.LAND || v.Op == token.LOR
	}
	return false
}
