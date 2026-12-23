package lang

import (
	"testing"
)

func TestDetectByHeuristics_json(t *testing.T) {
	lang, ok := DetectByHeuristics(`{"key": "value", "num": 42}`, "")
	if !ok || lang != "json" {
		t.Errorf("expected json/true, got %q/%v", lang, ok)
	}
}

func TestDetectByHeuristics_yamlK8s(t *testing.T) {
	src := "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: my-app"
	lang, ok := DetectByHeuristics(src, "")
	if !ok || lang != "yaml" {
		t.Errorf("expected yaml/true, got %q/%v", lang, ok)
	}
}

func TestDetectByHeuristics_go_tier1(t *testing.T) {
	lang, ok := DetectByHeuristics("package main\n\nfunc main() {}", "")
	if !ok || lang != "go" {
		t.Errorf("expected go/true, got %q/%v", lang, ok)
	}
}

func TestDetectByHeuristics_go_struct(t *testing.T) {
	lang, ok := DetectByHeuristics("type User struct {\n\tName string `json:\"name\"`\n}", "")
	if !ok || lang != "go" {
		t.Errorf("expected go/true, got %q/%v", lang, ok)
	}
}

func TestDetectByHeuristics_java_tier1(t *testing.T) {
	lang, ok := DetectByHeuristics("public class Foo {\n\tpublic static void main(String[] args) {}\n}", "")
	if !ok || lang != "java" {
		t.Errorf("expected java/true, got %q/%v", lang, ok)
	}
}

// A package-led Java class must NOT be claimed as Go. A Go package clause is a
// single bare identifier ("package main"); Java's is dotted with a semicolon
// ("package com.example;"). The old greedy `^package\s+\w+` matched both and,
// sitting above the Java rules, stole every package-led Java/Kotlin file as Go.
func TestDetectByHeuristics_javaWithPackage_notGo(t *testing.T) {
	java := "package com.example.demo;\n\nimport java.util.List;\nimport lombok.Getter;\n\n@Getter\npublic class Greeter {\n\tprivate final String name;\n}"
	lang, ok := DetectByHeuristics(java, "")
	if !ok || lang != "java" {
		t.Errorf("expected java/true for package-led Java, got %q/%v", lang, ok)
	}
}

func TestDetectByHeuristics_python(t *testing.T) {
	lang, ok := DetectByHeuristics("def greet(self):\n    return self.name", "")
	if !ok || lang != "python" {
		t.Errorf("expected python/true, got %q/%v", lang, ok)
	}
}

func TestDetectByHeuristics_sql(t *testing.T) {
	lang, ok := DetectByHeuristics("SELECT id, name FROM users WHERE active = 1", "")
	if !ok || lang != "sql" {
		t.Errorf("expected sql/true, got %q/%v", lang, ok)
	}
}

func TestDetectByHeuristics_bash_shebang(t *testing.T) {
	lang, ok := DetectByHeuristics("#!/bin/bash\necho hello", "")
	if !ok || lang != "bash" {
		t.Errorf("expected bash/true, got %q/%v", lang, ok)
	}
}

// E4: a function in JavaScript is identified as javascript, whichever of its
// forms it takes.
func TestDetectByHeuristics_javascript(t *testing.T) {
	cases := []struct{ name, input string }{
		{"E4 a 10-line function", "function total(items) {\n  let sum = 0;\n  for (const item of items) {\n    if (item.price === undefined) continue;\n    sum += item.price * item.qty;\n  }\n  const rounded = Math.round(sum * 100) / 100;\n  console.log(`total: ${rounded}`);\n  return rounded;\n}"},
		{"arrow functions", "const add = (a, b) => a + b;\nconst twice = x => add(x, x);\nexport default twice;"},
		{"a callback and strict equality", "items.forEach((item) => {\n  if (item.done !== true) queue.push(item);\n});"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if lang, ok := DetectByHeuristics(tc.input, ""); !ok || lang != "javascript" {
				t.Errorf("expected javascript/true, got %q/%v", lang, ok)
			}
		})
	}
}

func TestDetectByHeuristics_typescript(t *testing.T) {
	lang, ok := DetectByHeuristics("export interface User {\n  name: string\n  age: number\n}", "")
	if !ok || lang != "typescript" {
		t.Errorf("expected typescript/true, got %q/%v", lang, ok)
	}
}

func TestDetectByHeuristics_hint_trusted(t *testing.T) {
	// A known hint bypasses pattern matching
	lang, ok := DetectByHeuristics("x = 1", "python")
	if !ok || lang != "python" {
		t.Errorf("expected python/true from hint, got %q/%v", lang, ok)
	}
}

func TestDetectByHeuristics_unknownHint_falls_through(t *testing.T) {
	// Unrecognised hint does not short-circuit; heuristics still run
	_, ok := DetectByHeuristics("x = 1", "weirdlang")
	// We don't assert lang here — just that it doesn't panic and returns a bool
	_ = ok
}

func TestDetectByHeuristics_noMatch(t *testing.T) {
	_, ok := DetectByHeuristics("hello world", "")
	if ok {
		t.Error("expected no match for plain prose")
	}
}

// ── LooksLikeCode ────────────────────────────────────────────────────────────

// A brace that opens a line's block or alone closes one is a code brace; two
// such lines read as code with no other signal.
func TestLooksLikeCode_braceLines(t *testing.T) {
	cases := []struct{ name, input string }{
		{"opening and closing lines", "if ready {\nstart()\n}"},
		{"a trailing comment after the brace", "while ok { // loop\nstep()\n};"},
		{"a closing brace with a paren", "describe(x, {\ndone()\n})"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !LooksLikeCode(tc.input) {
				t.Errorf("brace lines must read as code: %q", tc.input)
			}
		})
	}
}

func TestLooksLikeCode_semicolons(t *testing.T) {
	src := "int x = 1;\nint y = 2;\nreturn x + y;"
	if !LooksLikeCode(src) {
		t.Error("expected semicolons to trigger tier-3")
	}
}

func TestLooksLikeCode_indentation(t *testing.T) {
	src := "if condition:\n    do_something()\n    do_more()\n    final_step()"
	if !LooksLikeCode(src) {
		t.Error("expected heavy indentation to trigger tier-3")
	}
}

func TestLooksLikeCode_weakSignal(t *testing.T) {
	// Single := hit — too weak for DetectByHeuristics but enough for LooksLikeCode
	src := "x := getValue()\nresult := process(x)\nreturn result"
	if !LooksLikeCode(src) {
		t.Error("expected single tier-2 weak signal to trigger tier-3")
	}
}

// Markdown is evidence of prose, not of code: a quote, a bold word or an inline
// code span in three lines of writing does not make them source.
func TestLooksLikeCode_prose(t *testing.T) {
	cases := []struct{ name, input string }{
		{"plain", "This is a normal paragraph.\nIt has two sentences.\nNo code here at all."},
		{"a quote line", "Some thoughts on the plan.\n> the part I disagree with\nAnd my reply to it."},
		{"a bold word", "First line of the notes.\nThis is **important** to remember.\nLast line."},
		{"an inline code span", "Run the `make` target first.\nThen check the output.\nThat is all."},
		{"a heading", "## Notes\nSome thoughts on the plan.\nAnd a reply."},
		{"an arrow", "go here -> there\nthen back -> home\nand rest a while"},
		{"E5 braces wrapping words", "The config uses {name} for the user.\nEach {key} maps to a {value} -> see below.\nThe {docs} page has {more}."},
		{"a `=>` between words", "map the input => output\nthen the output => store\nand rest a while"},
		{"a brace pair inside one sentence", "Write it as {a, b} or {c}.\nThen check the set {x}.\nDone."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if LooksLikeCode(tc.input) {
				t.Errorf("prose must not read as code: %q", tc.input)
			}
		})
	}
}

func TestLooksLikeCode_tooShort(t *testing.T) {
	src := "x := 1\nreturn x"
	if LooksLikeCode(src) {
		t.Error("expected two-line snippet to NOT trigger tier-3 (below length threshold)")
	}
}

func TestDetectByHeuristics_sqlWithLeadingComment(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{
			name:  "SELECT with leading SQL comment",
			input: "-- find active users\nSELECT id, name FROM users WHERE active = 1",
		},
		{
			name:  "SELECT with leading blank line",
			input: "\nSELECT id FROM users",
		},
		{
			name:  "INSERT with leading comment",
			input: "-- add user\nINSERT INTO users (name) VALUES ('alice')",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lang, ok := DetectByHeuristics(tc.input, "")
			if !ok || lang != "sql" {
				t.Errorf("expected sql detection, got lang=%q ok=%v", lang, ok)
			}
		})
	}
}

func TestDetectByHeuristics_markdown(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{
			name:  "Markdown Table",
			input: "| Header 1 | Header 2 |\n|---|---|\n| Cell 1 | Cell 2 |\n",
		},
		{
			name:  "Markdown Link",
			input: "Check out this [google link](https://google.com) for details.",
		},
		{
			name:  "Consecutive Bullets",
			input: "- Item one\n- Item two\n- Item three",
		},
		{
			name:  "Consecutive Numbered List",
			input: "1. First step\n2. Second step\n3. Third step",
		},
		{
			name:  "Nested Code Fence",
			input: "### Get User Profile\n```http\nGET https://api.github.com/users/octocat\nAccept: application/vnd.github.v3+json\nAuthorization: Bearer {{GITHUB_TOKEN}}\n```\n",
		},
		{
			name:  "Tier 2 Combination (Header + Bold)",
			input: "## Heading\nThis is some **bold** text to explain concepts.",
		},
		{
			name:  "Tier 2 Combination (Inline Code + Bold)",
			input: "Call `render` once, and **never** twice.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lang, ok := DetectByHeuristics(tc.input, "")
			if !ok || lang != "markdown" {
				t.Errorf("expected markdown detection, got lang=%q ok=%v", lang, ok)
			}
		})
	}
}

func TestDetectByHeuristics_canonicalization(t *testing.T) {
	cases := []struct {
		hint     string
		expected string
	}{
		{"md", "markdown"},
		{"markdown", "markdown"},
		{"cs", "csharp"},
		{"csharp", "csharp"},
		{"js", "javascript"},
		{"ts", "typescript"},
		{"rs", "rust"},
		{"yml", "yaml"},
	}
	for _, tc := range cases {
		lang, ok := DetectByHeuristics("some code block source", tc.hint)
		if !ok || lang != tc.expected {
			t.Errorf("expected hint %q to resolve to %q, got %q (ok=%v)", tc.hint, tc.expected, lang, ok)
		}
	}
}

// ── SQL ──────────────────────────────────────────────────────────────────────

// The shape a .sql file actually has: a comment, DDL spanning several lines, and
// a query whose clauses each start their own line. None of it fits on one line,
// which is what the single-line SELECT…FROM rule alone could see.
const sqlScript = `-- customer reporting
CREATE TABLE customers (
    id       INTEGER PRIMARY KEY,
    name     TEXT NOT NULL,
    active   BOOLEAN DEFAULT TRUE
);

SELECT c.id, c.name, COUNT(o.id) AS orders
FROM customers c
JOIN orders o ON o.customer_id = c.id
WHERE c.active = TRUE
GROUP BY c.id, c.name
ORDER BY orders DESC;
`

func TestDetectByHeuristics_sqlScript(t *testing.T) {
	lang, ok := DetectByHeuristics(sqlScript, "")
	if !ok || lang != "sql" {
		t.Errorf("expected sql/true for a multi-statement script, got %q/%v", lang, ok)
	}
}

func TestLooksLikeCode_sqlScript(t *testing.T) {
	if !LooksLikeCode(sqlScript) {
		t.Error("a SQL script must read as code")
	}
}

// A query whose clauses sit on their own lines — the formatting every SQL file
// uses and the one the old same-line rule could not see.
func TestLooksLikeCode_sqlQueryAcrossLines(t *testing.T) {
	src := "SELECT id, name\nFROM customers\nWHERE active = 1"
	if !LooksLikeCode(src) {
		t.Error("a clause-per-line query must read as code")
	}
}

func TestDetectByHeuristics_sqlStatements(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{"SELECT across lines", "SELECT id, name\nFROM customers\nWHERE active = 1;"},
		{"SELECT star", "SELECT *\nFROM orders;"},
		{"lowercase select", "select id, name\nfrom customers\nwhere active = 1;"},
		{"UPDATE with SET", "UPDATE customers\nSET active = FALSE\nWHERE id = 7;"},
		{"DELETE FROM", "DELETE FROM sessions\nWHERE expires_at < NOW();"},
		{"CREATE INDEX", "CREATE INDEX idx_customers_name ON customers (name);"},
		{"CREATE VIEW", "CREATE VIEW active_customers AS\nSELECT id FROM customers WHERE active;"},
		{"ALTER TABLE", "ALTER TABLE customers\n    ADD COLUMN email TEXT;"},
		{"TRUNCATE TABLE", "TRUNCATE TABLE audit_log;"},
		{"WITH CTE", "WITH recent AS (\n    SELECT id FROM orders\n)\nSELECT * FROM recent;"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lang, ok := DetectByHeuristics(tc.input, "")
			if !ok || lang != "sql" {
				t.Errorf("expected sql, got lang=%q ok=%v", lang, ok)
			}
		})
	}
}

// SELECT, FROM, WHERE and UPDATE are ordinary English words. Prose that uses
// them as such — with no table reference, no terminator, no comment and no
// clause starting its own line — is not SQL.
func TestDetectByHeuristics_proseUsingSQLWords_notSQL(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{
			name:  "instruction sentence",
			input: "Select an option from the menu where it makes sense.\nThen carry on.\nThat is all.",
		},
		{
			name:  "line-leading select",
			input: "select a file from the list and open it\nthe editor will do the rest\nnothing else is needed",
		},
		{
			name:  "update as a verb",
			input: "Update the release notes before you publish.\nAsk someone to read them.\nThen ship it.",
		},
		{
			name:  "delete as a verb",
			input: "Delete from the archive anything older than a year.\nKeep the index.\nRebuild it afterwards.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if lang, ok := DetectByHeuristics(tc.input, ""); ok && lang == "sql" {
				t.Errorf("prose must not be detected as sql: %q", tc.input)
			}
			if LooksLikeCode(tc.input) {
				t.Errorf("prose must not read as code: %q", tc.input)
			}
		})
	}
}

// A program that merely CONTAINS a query is that program, not SQL. Go says so
// with its package clause, which is matched ahead of any SQL rule.
func TestDetectByHeuristics_goHoldingAQuery_staysGo(t *testing.T) {
	src := "package store\n\nfunc active(db *sql.DB) {\n\tdb.Query(\"SELECT id, name FROM customers WHERE active = 1\")\n}"
	if lang, ok := DetectByHeuristics(src, ""); !ok || lang != "go" {
		t.Errorf("expected go, got %q/%v", lang, ok)
	}
}

func TestDetectByHeuristics_javascriptHoldingAQuery_notSQL(t *testing.T) {
	src := "const sql = \"SELECT id, name FROM customers WHERE active = 1\";\nfunction load(db) {\n  return db.query(sql);\n}"
	if lang, ok := DetectByHeuristics(src, ""); ok && lang == "sql" {
		t.Errorf("a query held in a string literal must not make the file sql; got %q/%v", lang, ok)
	}
}

// ── Block comments & JSDoc ───────────────────────────────────────────────────

func TestDetectByHeuristics_jsdoc(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{
			name:  "JSDoc typedef with properties",
			input: "/**\n * @typedef {Object} User\n * @property {string} id\n * @property {string} name\n */",
		},
		{
			name:  "JSDoc param and returns",
			input: "/**\n * Adds two numbers.\n * @param {number} a\n * @param {number} b\n * @returns {number}\n */",
		},
		{
			name:  "JSDoc continuation-only fragment",
			input: " * @typedef {Object} Item\n * @property {string} sku\n * @property {number} qty",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if lang, ok := DetectByHeuristics(tc.input, ""); !ok || lang != "javascript" {
				t.Errorf("expected javascript/true, got %q/%v", lang, ok)
			}
		})
	}
}

func TestDetectByHeuristics_blockCommentHeadersPreserveLanguage(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		wantLang string
	}{
		{
			name:     "Java with leading JavaDoc",
			input:    "/**\n * Greets a user.\n * @param name the user name\n */\npublic class Greeter {\n\tprivate final String name;\n}",
			wantLang: "java",
		},
		{
			name:     "TypeScript with leading JSDoc",
			input:    "/**\n * User shape.\n * @property {string} id\n */\nexport interface User {\n  id: string;\n}",
			wantLang: "typescript",
		},
		{
			name:     "JavaScript with leading plain block comment header",
			input:    "/*\n * License header\n * All rights reserved.\n */\nconst greet = (name) => {\n  console.log(name);\n};",
			wantLang: "javascript",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if lang, ok := DetectByHeuristics(tc.input, ""); !ok || lang != tc.wantLang {
				t.Errorf("expected %s/true, got %q/%v", tc.wantLang, lang, ok)
			}
		})
	}
}

func TestDetectByHeuristics_plainBlockCommentsAreCodeNotMarkdown(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{
			name:  "closed C-style block comment",
			input: "/*\n * Computes the checksum.\n * Returns zero on empty input.\n */",
		},
		{
			name:  "unclosed C-style block comment",
			input: "/*\n * Work in progress\n * Second comment line",
		},
		{
			name:  "unclosed JSDoc opener without tags",
			input: "/**\n * Summary line\n * More details here",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if lang, ok := DetectByHeuristics(tc.input, ""); ok || lang != "" {
				t.Errorf("plain block comment must not detect as a language (especially markdown), got %q/%v", lang, ok)
			}
			if !LooksLikeCode(tc.input) {
				t.Errorf("plain block comment must read as code via LooksLikeCode: %q", tc.input)
			}
		})
	}
}

// ── YAML ─────────────────────────────────────────────────────────────────────

func TestDetectByHeuristics_yaml(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{
			name:  "key with indented sequence",
			input: "fruits:\n  - apple\n  - banana",
		},
		{
			name:  "compose-style services with ports",
			input: "services:\n  web:\n    image: nginx\n    ports:\n      - \"80:80\"\n      - \"443:443\"",
		},
		{
			name:  "key with indented sequence of maps",
			input: "servers:\n  - name: web\n    port: 80\n  - name: api\n    port: 8080",
		},
		{
			name:  "top-level sequence of maps",
			input: "- name: web\n  port: 80\n- name: api\n  port: 8080",
		},
		{
			name:  "flat lowercase mapping",
			input: "name: sieve\nversion: 1\nauthor: stephen",
		},
		{
			name:  "multi-document YAML",
			input: "---\nname: a\nport: 80\n---\nname: b\nport: 81",
		},
		{
			name:  "nested mapping with capitalised keys",
			input: "Services:\n  Web:\n    Port: 80",
		},
		{
			name:  "sequence of maps with capitalised keys",
			input: "Servers:\n  - Name: web\n    Port: 80",
		},
		{
			name:  "OpenAPI path and status-code keys with list",
			input: "openapi: 3.0.0\npaths:\n  /pets:\n    get:\n      tags:\n        - pets\n        - public\n      responses:\n        '200':\n          description: ok",
		},
		{
			name:  "Kubernetes metadata with slash label and finalizers",
			input: "metadata:\n  labels:\n    app.kubernetes.io/name: web\n  finalizers:\n    - kubernetes.io/pv-protection\n    - finalizer.example.com/cleanup",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if lang, ok := DetectByHeuristics(tc.input, ""); !ok || lang != "yaml" {
				t.Errorf("expected yaml/true, got %q/%v", lang, ok)
			}
		})
	}
}

func TestDetectByHeuristics_markdownPreserved(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{
			name:  "prose heading with column-0 list",
			input: "Things to do:\n- buy milk\n- call Dave",
		},
		{
			name:  "prose heading with indented list",
			input: "Things to do:\n  - buy milk\n  - call Dave",
		},
		{
			name:  "single identifier key with column-0 scalar list",
			input: "Steps:\n- install\n- run",
		},
		{
			name:  "1-key scalar mapping bullets",
			input: "- Name: Stephen\n- Role: architect",
		},
		{
			name:  "nested markdown list",
			input: "- Parent\n  - Child a\n  - Child b",
		},
		{
			name:  "numbered list",
			input: "1. First\n2. Second",
		},
		{
			name:  "markdown with single-key YAML frontmatter",
			input: "---\ntitle: Note\n---\n\n# Note\n\n- a\n- b",
		},
		{
			name:  "markdown with two-key YAML frontmatter",
			input: "---\ntitle: Note\ndate: 2026-12-23\n---\n\n# Note\n\n- a\n- b",
		},
		{
			name:  "capitalised key over indented plain list",
			input: "Groceries:\n  - milk\n  - bread",
		},
		{
			name:  "note with heading, js fence holding JSDoc, and list",
			input: "# Docs\n\n```js\n/**\n * @param {string} name\n */\nfunction greet(name) { return name; }\n```\n\n- keep it short\n- include types",
		},
		{
			name:  "note with java fence holding JavaDoc and list without heading",
			input: "```java\n/**\n * @param name the user\n */\nString greet(String name) { return name; }\n```\n\n- keep it short\n- include types",
		},
		{
			name:  "prose heading over star bullets with JSDoc tags",
			input: "Rules for docs:\n* @param comes first\n* @returns comes last",
		},
		{
			name:  "lowercase spaced key over indented list",
			input: "things to buy:\n  - milk\n  - bread",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if lang, ok := DetectByHeuristics(tc.input, ""); !ok || lang != "markdown" {
				t.Errorf("expected markdown/true, got %q/%v", lang, ok)
			}
		})
	}
}

func TestDetectByHeuristics_nonYAMLGuards(t *testing.T) {
	cases := []struct {
		name            string
		input           string
		mustNotLookCode bool
	}{
		{
			name:  "markdown heading with flat key-value lines",
			input: "## Meeting Notes\nDate: 2026-12-23\nAuthor: Stephen",
		},
		{
			name:  "JS object literal (flow-style)",
			input: `{ name: "a", version: 1 }`,
		},
		{
			name:  "CSS declarations",
			input: "color: red;\nmargin: 0;",
		},
		{
			name:  "empty headings",
			input: "Notes:\nSummary:",
		},
		{
			name:            "contact lines",
			input:           "Name: Stephen Quinn\nPhone: 555 0100\nRole: architect",
			mustNotLookCode: true,
		},
		{
			name:            "email headers",
			input:           "From: dave@example.com\nTo: aggy@example.com\nDate: 23 December",
			mustNotLookCode: true,
		},
		{
			name:            "flat lowercase spaced keys",
			input:           "things to buy: milk and bread\npeople to call: Sam and Alex",
			mustNotLookCode: true,
		},
		{
			name:            "flat lowercase mixed plain and spaced keys",
			input:           "todo: milk and bread\npeople to call: Sam and Alex",
			mustNotLookCode: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if lang, ok := DetectByHeuristics(tc.input, ""); ok && lang == "yaml" {
				t.Errorf("must not detect as yaml, got %q/%v", lang, ok)
			}
			if tc.mustNotLookCode && LooksLikeCode(tc.input) {
				t.Errorf("must not read as code via LooksLikeCode: %q", tc.input)
			}
		})
	}
}
