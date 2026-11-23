package infrastructure

import (
	"bytes"
	"testing"
)

var tomlTestEntryPath = []string{"mcp_servers", "portico"}

func TestTOMLRemoveSubtreeStandardTables(t *testing.T) {
	t.Run("table and sub-table among unrelated content", func(t *testing.T) {
		original := "# top comment\n" +
			"model = \"gpt-5\"  # keep me\n" +
			"\n" +
			"[mcp_servers.other]\n" +
			"command = 'x' # user server\n" +
			"\n" +
			"[mcp_servers.portico]\n" +
			"url = \"http://relay/mcp\"\n" +
			"\n" +
			"[mcp_servers.portico.http_headers]\n" +
			"Authorization = \"Bearer portico\"\n" +
			"\n" +
			"[profiles.fast]\n" +
			"model = \"o4-mini\"\n"
		// Only the lines that define the subtree go. Blank lines are not part
		// of it and stay where they were.
		want := "# top comment\n" +
			"model = \"gpt-5\"  # keep me\n" +
			"\n" +
			"[mcp_servers.other]\n" +
			"command = 'x' # user server\n" +
			"\n" +
			"\n" +
			"\n" +
			"[profiles.fast]\n" +
			"model = \"o4-mini\"\n"
		tomlTestAssertBytes(t, tomlTestRemove(t, []byte(original), tomlTestEntryPath), want)
	})

	t.Run("sub-table separated from its parent by another table", func(t *testing.T) {
		original := "[mcp_servers.portico]\nurl = \"x\"\n[other]\nk = 1\n[mcp_servers.portico.http_headers]\nAuthorization = \"z\"\n"
		tomlTestAssertBytes(t, tomlTestRemove(t, []byte(original), tomlTestEntryPath), "[other]\nk = 1\n")
	})

	t.Run("comments on removed lines go, standalone comments stay", func(t *testing.T) {
		original := "[mcp_servers.portico] # ours\n# note\nurl = \"x\" # trailing\n"
		tomlTestAssertBytes(t, tomlTestRemove(t, []byte(original), tomlTestEntryPath), "# note\n")
	})

	t.Run("header without keys", func(t *testing.T) {
		tomlTestAssertBytes(t, tomlTestRemove(t, []byte("a = 1\n[mcp_servers.portico]\n"), tomlTestEntryPath), "a = 1\n")
	})

	t.Run("table that only exists through a sub-table", func(t *testing.T) {
		original := "[mcp_servers.portico.http_headers]\nAuthorization = \"z\"\n[x]\n"
		tomlTestAssertBytes(t, tomlTestRemove(t, []byte(original), tomlTestEntryPath), "[x]\n")
	})

	t.Run("quoted key in header", func(t *testing.T) {
		original := "[mcp_servers.\"portico\"]\nurl = \"x\"\n[a]\n"
		tomlTestAssertBytes(t, tomlTestRemove(t, []byte(original), tomlTestEntryPath), "[a]\n")
	})

	t.Run("sibling sharing a name prefix is untouched", func(t *testing.T) {
		original := "[mcp_servers.portico-dev]\nurl = \"x\"\n[mcp_servers.portico]\nurl = \"y\"\n"
		tomlTestAssertBytes(t, tomlTestRemove(t, []byte(original), tomlTestEntryPath), "[mcp_servers.portico-dev]\nurl = \"x\"\n")
	})
}

func TestTOMLRemoveSubtreeNonScalarMembers(t *testing.T) {
	original := "[mcp_servers.portico]\n" +
		"url = \"x\"\n" +
		"enabled_tools = [\n" +
		"  \"a\",\n" +
		"  \"b\", # inside the array\n" +
		"]\n" +
		"http_headers = { Authorization = \"z\" }\n" +
		"[mcp_servers.portico.env]\n" +
		"K = \"\"\"\n" +
		"multi\n" +
		"line\"\"\"\n" +
		"[[mcp_servers.portico.extra]]\n" +
		"n = 1\n" +
		"[[mcp_servers.portico.extra]]\n" +
		"n = 2\n" +
		"[keep]\n" +
		"v = true\n"
	tomlTestAssertBytes(t, tomlTestRemove(t, []byte(original), tomlTestEntryPath), "[keep]\nv = true\n")
}

func TestTOMLRemoveSubtreeDottedAndInline(t *testing.T) {
	tests := []struct {
		name     string
		original string
		want     string
	}{
		{
			name:     "root dotted keys",
			original: "mcp_servers.other.url = \"y\"\nmcp_servers.portico.url = \"x\"\nmcp_servers.portico.http_headers.Authorization = \"z\"\n",
			want:     "mcp_servers.other.url = \"y\"\n",
		},
		{
			name:     "dotted keys in the parent table",
			original: "[mcp_servers]\nother.url = \"y\"\nportico.url = \"x\"\nportico.http_headers.Authorization = \"z\"\n",
			want:     "[mcp_servers]\nother.url = \"y\"\n",
		},
		{
			name:     "inline assignment in the parent table",
			original: "[mcp_servers]\nportico = { url = \"x\", http_headers = { Authorization = \"z\" } }\nother = { url = \"y\" }\n",
			want:     "[mcp_servers]\nother = { url = \"y\" }\n",
		},
		{
			name:     "first member of an inline parent",
			original: "mcp_servers = { portico = { url = \"x\" }, other = { url = \"y\" } }\n",
			want:     "mcp_servers = { other = { url = \"y\" } }\n",
		},
		{
			name:     "last member of an inline parent",
			original: "mcp_servers = { other = { url = \"y\" }, portico = { url = \"x\" } }\n",
			want:     "mcp_servers = { other = { url = \"y\" } }\n",
		},
		{
			// The now empty parent was not created by this edit and is left alone.
			name:     "only member of an inline parent",
			original: "mcp_servers = { portico = { url = \"x\" } }\n",
			want:     "mcp_servers = {  }\n",
		},
		{
			name:     "scalar at the path",
			original: "[mcp_servers]\nportico = \"x\"\nother = \"y\"\n",
			want:     "[mcp_servers]\nother = \"y\"\n",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			tomlTestAssertBytes(t, tomlTestRemove(t, []byte(test.original), tomlTestEntryPath), test.want)
		})
	}
}

func TestTOMLRemoveSubtreeRoundTripWithFieldEdits(t *testing.T) {
	urlPath := []string{"mcp_servers", "portico", "url"}
	headerPath := []string{"mcp_servers", "portico", "http_headers", "Authorization"}
	originals := map[string]string{
		"empty document":            "",
		"final newline":             "model = \"gpt-5\"\n",
		"missing final newline":     "model = \"gpt-5\"",
		"crlf":                      "model = \"gpt-5\"\r\n\r\n[profiles.fast]\r\nmodel = \"o4-mini\"\r\n",
		"crlf missing final":        "model = \"gpt-5\"\r\n[profiles.fast]\r\nmodel = \"o4-mini\"",
		"other server and comments": "[mcp_servers.other]\ncommand = \"x\"\n\n# tail comment\n",
		"dotted siblings":           "[mcp_servers]\nother.command = \"x\"\n",
		"inline parent":             "mcp_servers = { other = { command = \"x\" } }\n",
		"trailing blank lines":      "model = \"gpt-5\"\n\n\n",
	}
	for name, original := range originals {
		t.Run(name, func(t *testing.T) {
			created := tomlTestApply(t, []byte(original), urlPath, `"http://relay/mcp"`, true)
			created = tomlTestApply(t, created, headerPath, `"Bearer portico"`, true)
			if bytes.Equal(created, []byte(original)) {
				t.Fatal("field edits did not change the document")
			}
			tomlTestAssertBytes(t, tomlTestRemove(t, created, tomlTestEntryPath), original)
		})
	}
}

func TestTOMLRemoveSubtreeAbsentPathIsNoop(t *testing.T) {
	documents := map[string]string{
		"no such table":            "a = 1\n[mcp_servers.other]\nurl = \"x\"\n",
		"empty document":           "",
		"parent is a scalar":       "mcp_servers = 1\n",
		"parent is an array table": "[[mcp_servers]]\nportico = 1\n",
	}
	for name, document := range documents {
		t.Run(name, func(t *testing.T) {
			tomlTestAssertBytes(t, tomlTestRemove(t, []byte(document), tomlTestEntryPath), document)
		})
	}
}

func TestTOMLRemoveSubtreeRejectsInvalidInput(t *testing.T) {
	invalid := []byte("[mcp_servers\nbroken")
	before := append([]byte(nil), invalid...)
	if _, err := removeTOMLSubtree(invalid, tomlTestEntryPath); err == nil {
		t.Fatal("expected invalid TOML to be rejected")
	}
	if !bytes.Equal(invalid, before) {
		t.Fatal("invalid input was modified")
	}
	if _, err := removeTOMLSubtree([]byte("a = 1\n"), nil); err == nil {
		t.Fatal("expected an empty path to be rejected")
	}
}

func tomlTestRemove(t *testing.T, data []byte, path []string) []byte {
	t.Helper()
	before := append([]byte(nil), data...)
	result, err := removeTOMLSubtree(data, path)
	if err != nil {
		t.Fatalf("removeTOMLSubtree(%s): %v", formatTOMLPath(path), err)
	}
	if !bytes.Equal(data, before) {
		t.Fatalf("input modified:\nbefore %q\nafter  %q", before, data)
	}
	return result
}
