package audit

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode"

	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestActionLabel(t *testing.T) {
	for _, tc := range []struct{ action, want string }{
		{"session.login", "登录"},
		{"member.grant.export", "导出成员连接链接"},
		{"node.enrollment.reset", "重置节点注册"},
		{"node.telemetry_settings.update", "更新节点监控设置"},
		{"engine.apply", "提交应用引擎配置任务"},
		{"engine.sync", "提交引擎同步任务"},
		{"traffic.calibrate", "提交流量校准任务"},
		{"backup.restore.schedule", "安排备份恢复"},
		{"protocol_preset.update", "更新协议预设"},
		{"outbound.save", "保存共享出口"},
		{"future.action", "未知操作"},
		{"", "未知操作"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			if got := ActionLabel(tc.action); got != tc.want {
				t.Fatalf("ActionLabel(%q) = %q, want %q", tc.action, got, tc.want)
			}
		})
	}
}

// Inspect the action arguments at the writers and at the call sites of wrappers
// that forward an action. A new dynamic writer must define its possible codes.
func TestStoredActionsHaveLabels(t *testing.T) {
	fset := token.NewFileSet()
	internal := os.DirFS("..")
	err := fs.WalkDir(internal, ".", func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			return err
		}
		src, err := fs.ReadFile(internal, file)
		if err != nil {
			return err
		}
		parsed, err := parser.ParseFile(fset, file, src, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if ok && fn.Body != nil {
				checkAuditWriters(t, fset, fn)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func checkAuditWriters(t *testing.T, fset *token.FileSet, fn *ast.FuncDecl) {
	t.Helper()
	writers := map[string]int{"audit": 3, "AuditSystem": 2, "finishCertificate": 4, "saveSubscriptionTemplate": 4, "submitRelay": 3}
	for n := range ast.Preorder(fn.Body) {
		if lit, ok := n.(*ast.BasicLit); ok && fn.Name.Name != "audit" && strings.Contains(strings.ToLower(lit.Value), "insert into audit_logs") {
			t.Errorf("%s: write audit actions through audit()", fset.Position(n.Pos()))
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			continue
		}
		var name string
		switch f := call.Fun.(type) {
		case *ast.Ident:
			name = f.Name
		case *ast.SelectorExpr:
			name = f.Sel.Name
		}
		i, ok := writers[name]
		if !ok {
			continue
		}
		pos := fset.Position(call.Pos())
		check := func(code string) {
			if label := ActionLabel(code); label == "未知操作" || strings.IndexFunc(label, func(r rune) bool { return unicode.Is(unicode.Han, r) }) < 0 {
				t.Errorf("%s: missing Chinese audit label for %q", pos, code)
			}
		}
		if lit, ok := call.Args[i].(*ast.BasicLit); ok {
			code := auditLiteral(t, lit)
			if name == "submitRelay" {
				code = "relay." + code
			}
			check(code)
			continue
		}
		switch fn.Name.Name {
		case "AuditSystem", "finishCertificate", "saveSubscriptionTemplate", "submitRelay":
			// The action is supplied by the caller, whose literal argument is checked above.
		case "createPreset", "rotateSubscriptionTx", "SetMemberDisabled", "createTypedTask":
			checkAssignedActions(t, fn, "action", "", check)
		case "SaveAgentUserAgent":
			for _, action := range []string{"configure", "off", "observe", "enforce", "prepare", "cancel", "activate", "rollback", "retire"} {
				check("settings.agent_user_agent." + action)
			}
		case "queueAgentUpdate":
			checkAssignedActions(t, fn, "source", "agent.update.", check)
		case "queueEngineOperation":
			for _, code := range []string{"engine.install", "engine.upgrade", "engine.start", "engine.stop", "engine.uninstall", "engine.apply", "engine.inspect", v1.EngineUserListOperation} {
				check(code)
			}
		case "AssignCategories":
			for n := range ast.Preorder(fn.Body) {
				if clause, ok := n.(*ast.CaseClause); ok {
					for _, expr := range clause.List {
						check("node.categories." + auditLiteral(t, expr))
					}
				}
			}
		case "replyCertificate":
			for _, op := range []string{v1.CertificateSyncOperation, v1.CertificateInspectOperation} {
				for _, state := range []string{"pending", "syncing", "active", "stopped_ready", "failed", "unknown", "restore_pending"} {
					check(op + "." + state)
				}
			}
		default:
			t.Errorf("%s: add coverage for the dynamic audit action in %s", pos, fn.Name.Name)
		}
	}
}

func auditLiteral(t *testing.T, expr ast.Expr) string {
	t.Helper()
	lit, ok := expr.(*ast.BasicLit)
	if !ok {
		t.Fatalf("expected a literal audit code, got %T", expr)
	}
	value, err := strconv.Unquote(lit.Value)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func checkAssignedActions(t *testing.T, fn *ast.FuncDecl, variable, prefix string, check func(string)) {
	t.Helper()
	found := false
	for n := range ast.Preorder(fn.Body) {
		assign, ok := n.(*ast.AssignStmt)
		if !ok {
			continue
		}
		for i, left := range assign.Lhs {
			if id, ok := left.(*ast.Ident); ok && id.Name == variable {
				if i >= len(assign.Rhs) {
					t.Fatalf("unresolved %s in %s", variable, fn.Name.Name)
				}
				check(prefix + auditLiteral(t, assign.Rhs[i]))
				found = true
			}
		}
	}
	if !found {
		t.Errorf("no assignments to %s in %s", variable, fn.Name.Name)
	}
}
