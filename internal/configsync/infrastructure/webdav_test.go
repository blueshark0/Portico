package infrastructure

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	app "portico/internal/configsync/application"
	d "portico/internal/configsync/domain"
)

func TestWebDAVListingAndMissingDirectory(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PROPFIND" {
			t.Errorf("unexpected write %s", r.Method)
		}
		switch r.URL.Path {
		case "/dav/":
			if r.Header.Get("Depth") != "0" {
				t.Error("unexpected root depth")
			}
			w.WriteHeader(http.StatusMultiStatus)
			fmt.Fprint(w, `<d:multistatus xmlns:d="DAV:"><d:response><d:href>/dav/</d:href></d:response></d:multistatus>`)
		case "/dav/cloud/":
			if r.Header.Get("Depth") != "1" {
				t.Error("unexpected folder depth")
			}
			w.WriteHeader(http.StatusMultiStatus)
			fmt.Fprint(w, `<d:multistatus xmlns:d="DAV:">
    <d:response><d:href>/dav/cloud/</d:href></d:response>
    <d:response><d:href>/dav/cloud/portico.config.v1.enc.json</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop></d:propstat></d:response>
    <d:response><d:href>/dav/cloud/portico.config.v2.enc.json</d:href></d:response>
    <d:response><d:href>/dav/cloud/portico%2Econfig.v2.enc.json</d:href></d:response>
    <d:response><d:href>/dav/cloud/other.json</d:href></d:response>
   </d:multistatus>`)
		case "/dav/auth/":
			w.WriteHeader(http.StatusUnauthorized)
		case "/dav/html/":
			fmt.Fprint(w, "<html></html>")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	c := NewWebDAVClient()
	ctx := t.Context()
	settings := d.SyncSettings{Endpoint: server.URL + "/dav", RemotePath: "/cloud"}
	names, err := c.List(ctx, settings)
	if err != nil || len(names) != 1 || names[0] != d.LegacyRemoteSnapshotFileV2 {
		t.Fatalf("listing: %v %v", names, err)
	}
	settings.RemotePath = "/missing"
	must(t, c.TestConnection(ctx, settings))
	for _, path := range []string{"/auth", "/html"} {
		settings.RemotePath = path
		if c.TestConnection(ctx, settings) == nil {
			t.Fatalf("accepted %s", path)
		}
	}
	settings.Endpoint = server.URL + "/invalid"
	if c.TestConnection(ctx, settings) == nil {
		t.Fatal("non-DAV endpoint accepted")
	}
}

func TestWebDAVLimitsAndConditionalCreate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Length", strconv.Itoa(d.MaxSnapshotBytes+1))
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.Header.Get("If-None-Match") != "*" {
			t.Error("overwriting PUT")
		}
		w.WriteHeader(http.StatusPreconditionFailed)
	}))
	defer server.Close()
	c := NewWebDAVClient()
	settings := d.SyncSettings{Endpoint: server.URL, RemotePath: "/"}
	if _, err := c.Download(t.Context(), settings, "sample"); !errors.Is(err, app.ErrOversize) {
		t.Fatal(err)
	}
	if err := c.Upload(t.Context(), settings, "sample", []byte("test")); !errors.Is(err, app.ErrStale) {
		t.Fatal(err)
	}
}

func TestWebDAVUploadCreatesOnlyMissingCollections(t *testing.T) {
	var mu sync.Mutex
	var created, uploaded []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case "PROPFIND":
			if r.URL.Path != "/dav/shared/" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusMultiStatus)
			fmt.Fprint(w, `<multistatus xmlns="DAV:"><response><href>/dav/shared/</href></response></multistatus>`)
		case "MKCOL":
			if r.URL.Path == "/dav/shared" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			created = append(created, r.URL.Path)
			w.WriteHeader(http.StatusCreated)
		case "PUT":
			uploaded = append(uploaded, r.URL.Path)
			w.WriteHeader(http.StatusCreated)
		default:
			t.Errorf("unexpected %s", r.Method)
		}
	}))
	defer server.Close()
	c := NewWebDAVClient()
	for _, dir := range []string{"/shared", "/shared/team/work"} {
		settings := d.SyncSettings{Endpoint: server.URL + "/dav", RemotePath: dir}
		must(t, c.Upload(t.Context(), settings, "config", []byte("test")))
	}
	mu.Lock()
	defer mu.Unlock()
	if len(created) != 2 || created[0] != "/dav/shared/team" || created[1] != "/dav/shared/team/work" ||
		len(uploaded) != 2 || uploaded[0] != "/dav/shared/config" || uploaded[1] != "/dav/shared/team/work/config" {
		t.Fatalf("created %v, uploaded %v", created, uploaded)
	}
}
