package api_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"transform-deploy/control-plane/tests/support"
)

type blobStoreView struct {
	ID, Name, Region, Access string
	S3Endpoint               string `json:"s3_endpoint"`
	Size, Objects            int64
	Connections              []struct {
		ID, Prefix string
		TokenKind  *string `json:"token_kind"`
		Vars       []string
	}
}

func (w *world) envKeys(t *testing.T, se any) map[string]bool {
	t.Helper()
	rows, err := w.app.Store.Pool.Query(context.Background(), `select key, is_secret from env_vars where service_env_id = $1`, se)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		var secret bool
		if err := rows.Scan(&k, &secret); err != nil {
			t.Fatal(err)
		}
		out[k] = secret
	}
	return out
}

// Stores, connections writing variables, tokens and the /blob/v1 data plane, rotation, and deleting a store.
func TestBlobStoresConnectionsAndTheDataPlane(t *testing.T) {
	w := newWorldWith(t, support.WithEnv("CP_BLOB_REGIONS", "fra1=Frankfurt, Germany;iad1=Washington, D.C., USA"))
	w.app.App.API.Blob = support.S3Mock(t)
	se := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "production")
	base := "/api/v1/orgs/alpha"
	if r := w.viewer.Do("GET", base+"/blob-regions", nil); r.Status != 200 || !strings.Contains(r.Body, `"label":"Frankfurt, Germany"`) {
		t.Fatalf("regions: %d %s", r.Status, r.Body)
	}
	for _, bad := range []map[string]any{{"name": "-bad", "region": "fra1", "access": "private"}, {"name": "ok", "region": "mars", "access": "private"}} {
		if r := w.dev.Do("POST", base+"/stores", bad); r.Status != 400 {
			t.Fatalf("%v: %d", bad, r.Status)
		}
	}
	r := w.dev.Do("POST", base+"/stores", map[string]any{"name": "assets", "region": "fra1", "access": "private",
		"connect": map[string]any{"project_id": w.alphaProject, "prefix": "BLOB"}})
	if r.Status != 201 {
		t.Fatalf("create: %d %s", r.Status, r.Body)
	}
	var st blobStoreView
	r.JSON(&st)
	if len(st.Connections) != 1 || strings.Join(st.Connections[0].Vars, ",") != "BLOB_STORE_ID,BLOB_READ_WRITE_TOKEN" || !strings.HasSuffix(st.S3Endpoint, "/s3") {
		t.Fatalf("%s", r.Body)
	}
	if keys := w.envKeys(t, se); !keys["BLOB_READ_WRITE_TOKEN"] || keys["BLOB_STORE_ID"] {
		t.Fatalf("variables: %v", keys)
	}
	if r := w.dev.Do("POST", base+"/stores", map[string]any{"name": "more", "region": "fra1", "access": "private"}); r.Status != 409 || !strings.Contains(r.Body, "Your plan allows 1 blob store.") {
		t.Fatalf("hobby limit: %d %s", r.Status, r.Body)
	}
	support.SetPlan(t, w.app, "alpha", "team")
	if r := w.dev.Do("POST", base+"/stores", map[string]any{"name": "ASSETS", "region": "fra1", "access": "private"}); r.Status != 409 || !strings.Contains(r.Body, "already exists") {
		t.Fatalf("name taken: %d %s", r.Status, r.Body)
	}
	r = w.dev.Do("POST", base+"/stores", map[string]any{"name": "media", "region": "iad1", "access": "private"})
	var other blobStoreView
	r.JSON(&other)
	if r := w.dev.Do("POST", base+"/stores/"+other.ID+"/connections", map[string]any{"project_id": w.alphaProject, "prefix": "BLOB"}); r.Status != 409 ||
		!strings.Contains(r.Body, "BLOB_STORE_ID is already set on api (production). Pick another prefix.") {
		t.Fatalf("clash: %d %s", r.Status, r.Body)
	}
	if r := w.dev.Do("POST", base+"/stores/"+other.ID+"/connections", map[string]any{"project_id": w.alphaProject, "prefix": "MEDIA", "s3": true}); r.Status != 403 {
		t.Fatalf("a developer made S3 keys: %d", r.Status)
	}

	// Tokens and the data plane.
	tok := func(kind string) string {
		r := w.dev.Do("POST", base+"/stores/"+st.ID+"/tokens", map[string]any{"kind": kind, "expires_in_days": 30})
		var out struct{ Value string }
		r.JSON(&out)
		if r.Status != 201 || !strings.HasPrefix(out.Value, "trf_blob_") {
			t.Fatalf("token: %d %s", r.Status, r.Body)
		}
		return out.Value
	}
	rw, ro := tok("read_write"), tok("read_only")
	call := func(method, path, token string, body []byte) (int, string) {
		req, _ := http.NewRequestWithContext(context.Background(), method, w.app.URL+"/blob/v1/"+st.ID+path, bytes.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set("Content-Type", "text/plain")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, body := call("PUT", "/docs/readme.txt", rw, []byte("hello blob")); code != 201 || !strings.Contains(body, `"size":10`) {
		t.Fatalf("put: %d %s", code, body)
	}
	if code, _ := call("PUT", "/docs/x.txt", ro, []byte("no")); code != 403 {
		t.Fatalf("read-only wrote: %d", code)
	}
	if code, body := call("GET", "/docs/readme.txt", ro, nil); code != 200 || body != "hello blob" {
		t.Fatalf("get: %d %q", code, body)
	}
	if code, _ := call("GET", "/docs/readme.txt", "", nil); code != 401 {
		t.Fatalf("anonymous private: %d", code)
	}
	if r := w.admin.Do("PATCH", base+"/stores/"+st.ID, map[string]any{"access": "public"}); r.Status != 200 {
		t.Fatalf("public: %d", r.Status)
	}
	if code, body := call("GET", "/docs/readme.txt", "", nil); code != 200 || body != "hello blob" {
		t.Fatalf("anonymous public: %d %q", code, body)
	}
	if code, _ := call("PUT", "/docs/y.txt", "", []byte("no")); code != 401 {
		t.Fatalf("anonymous write: %d", code)
	}
	// The API side: listing with folders, both upload forms, a folder.
	upload := w.app.Anonymous("PUT", base+"/stores/"+st.ID+"/blobs?pathname=img/logo.png", "PNG bytes", "Content-Type", "application/octet-stream", "Authorization", "Bearer "+w.dev.Token)
	if upload.Status != 201 || !strings.Contains(upload.Body, `"content_type":"image/png"`) {
		t.Fatalf("octet-stream upload: %d %s", upload.Status, upload.Body)
	}
	// A file larger than an ordinary API request may be (CP_MAX_BODY_BYTES, 1 MiB), as the dashboard sends it: the bytes
	// themselves, named and typed in the query. The same bytes come back.
	big := strings.Repeat("0123456789abcdef", 3<<16) // 3 MiB
	upload = w.app.Anonymous("PUT", base+"/stores/"+st.ID+"/blobs?pathname=big/data.bin&content_type=application%2Fx-test", big,
		"Content-Type", "application/octet-stream", "Authorization", "Bearer "+w.dev.Token)
	if upload.Status != 201 || !strings.Contains(upload.Body, `"size":3145728`) || !strings.Contains(upload.Body, `"content_type":"application/x-test"`) {
		t.Fatalf("a 3 MiB upload: %d %.300s", upload.Status, upload.Body)
	}
	if code, body := call("GET", "/big/data.bin", rw, nil); code != 200 || body != big {
		t.Fatalf("the 3 MiB file back: %d, %d bytes", code, len(body))
	}
	// Only a file is let through at that size: anything else sent to the API keeps the ordinary limit.
	if r := w.app.Anonymous("PUT", base+"/stores/"+st.ID+"/blobs", `{"pathname":"x","size":1,"pad":"`+big+`"}`,
		"Content-Type", "application/json", "Authorization", "Bearer "+w.dev.Token); r.Status != 413 {
		t.Fatalf("a 3 MiB JSON body: %d", r.Status)
	}
	if r := w.dev.Do("PUT", base+"/stores/"+st.ID+"/blobs", map[string]any{"pathname": "notes.md", "size": 42, "content_type": "text/markdown"}); r.Status != 201 {
		t.Fatalf("json upload: %d %s", r.Status, r.Body)
	}
	if r := w.dev.Do("POST", base+"/stores/"+st.ID+"/folders", map[string]any{"path": "empty"}); r.Status != 201 || !strings.Contains(r.Body, `"pathname":"empty/"`) {
		t.Fatalf("folder: %d %s", r.Status, r.Body)
	}
	r = w.viewer.Do("GET", base+"/stores/"+st.ID+"/blobs?prefix=", nil)
	if r.Status != 200 || !strings.Contains(r.Body, `"folders":["big/","docs/","empty/","img/"]`) || !strings.Contains(r.Body, `"pathname":"notes.md"`) {
		t.Fatalf("listing: %d %s", r.Status, r.Body)
	}
	if r := w.dev.Do("DELETE", base+"/stores/"+st.ID+"/blobs?pathname=docs/", nil); r.Status != 204 {
		t.Fatalf("delete folder: %d", r.Status)
	}
	if code, _ := call("GET", "/docs/readme.txt", rw, nil); code != 404 {
		t.Fatalf("after delete: %d", code)
	}

	// Rotation replaces the connection's token at once; the credentials list says so.
	if r := w.admin.Do("POST", base+"/stores/"+st.ID+"/rotate", map[string]any{"delay_days": 0}); r.Status != 200 || !strings.Contains(r.Body, `"old_token_valid_until":null`) {
		t.Fatalf("rotate: %d %s", r.Status, r.Body)
	}
	var creds struct {
		Tokens []struct {
			Name, Status string
			ConnectionID *string `json:"connection_id"`
		}
	}
	w.viewer.Do("GET", base+"/stores/"+st.ID+"/credentials", nil).JSON(&creds)
	active, revoked := 0, 0
	for _, c := range creds.Tokens {
		if c.ConnectionID == nil {
			continue
		}
		if c.Status == "active" {
			active++
		} else {
			revoked++
		}
	}
	if active != 1 || revoked != 1 {
		t.Fatalf("after rotation: %+v", creds.Tokens)
	}
	// env-local gives a developer's machine its own variables.
	r = w.dev.Do("POST", base+"/stores/"+st.ID+"/env-local", map[string]any{"prefix": "BLOB", "token_kind": "read_only"})
	if r.Status != 201 || !strings.Contains(r.Body, "BLOB_STORE_ID="+st.ID) || !strings.Contains(r.Body, "BLOB_READ_ONLY_TOKEN=trf_blob_ro_") {
		t.Fatalf("env-local: %d %s", r.Status, r.Body)
	}
	// Usage was counted.
	if r := w.viewer.Do("GET", base+"/blob-usage", nil); r.Status != 200 || !strings.Contains(r.Body, `"name":"assets"`) || strings.Contains(r.Body, `"advanced":0,"id":"`+st.ID) {
		t.Fatalf("usage: %d %s", r.Status, r.Body)
	}
	// Deleting needs the name and the phrase, and takes the variables away.
	if r := w.admin.Do("DELETE", base+"/stores/"+st.ID, map[string]any{"confirm": []string{"assets"}}); r.Status != 400 {
		t.Fatalf("unconfirmed: %d", r.Status)
	}
	if r := w.admin.Do("DELETE", base+"/stores/"+st.ID, map[string]any{"confirm": []string{"assets", "delete my blob"}}); r.Status != 204 {
		t.Fatalf("delete: %d %s", r.Status, r.Body)
	}
	if keys := w.envKeys(t, se); len(keys) != 0 {
		t.Fatalf("variables left: %v", keys)
	}
	if code, _ := call("GET", "/notes.md", rw, nil); code != 404 {
		t.Fatalf("a deleted store answered: %d", code)
	}
}

// The S3-compatible API answers a stock S3 client signing with an access key of the store.
func TestTheS3APIAnswersAnS3Client(t *testing.T) {
	w := newWorldWith(t, support.WithEnv("CP_BLOB_S3_HOST", "s3.platform.test"))
	w.app.App.API.Blob = support.S3Mock(t)
	support.SetPlan(t, w.app, "alpha", "team")
	r := w.dev.Do("POST", "/api/v1/orgs/alpha/stores", map[string]any{"name": "data", "region": "default", "access": "private"})
	var st blobStoreView
	r.JSON(&st)
	if r.Status != 201 || st.S3Endpoint != "http://s3.platform.test" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	r = w.admin.Do("POST", "/api/v1/orgs/alpha/stores/"+st.ID+"/access-keys", map[string]any{"name": "ci"})
	var key struct {
		Key struct {
			ID          string
			AccessKeyID string `json:"access_key_id"`
		}
		Secret string `json:"secret_access_key"`
	}
	r.JSON(&key)
	if r.Status != 201 || !strings.HasPrefix(key.Key.AccessKeyID, "TKIA") || len(key.Secret) != 40 {
		t.Fatalf("key: %d %s", r.Status, r.Body)
	}
	addr := strings.TrimPrefix(w.app.URL, "http://")
	_, port, _ := net.SplitHostPort(addr)
	tr := &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}
	client := func(secret string) *minio.Client {
		c, err := minio.New("s3.platform.test:"+port, &minio.Options{Creds: credentials.NewStaticV4(key.Key.AccessKeyID, secret, ""),
			Region: "default", BucketLookup: minio.BucketLookupPath, Transport: tr})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := client(key.Secret)
	ctx := context.Background()
	body := []byte(strings.Repeat("0123456789", 1000))
	if _, err := c.PutObject(ctx, st.ID, "reports/q3.csv", bytes.NewReader(body), int64(len(body)), minio.PutObjectOptions{ContentType: "text/csv"}); err != nil {
		t.Fatalf("put: %v", err)
	}
	obj, err := c.GetObject(ctx, st.ID, "reports/q3.csv", minio.GetObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(obj)
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("get: %v, %d bytes", err, len(got))
	}
	var keys []string
	for o := range c.ListObjects(ctx, st.ID, minio.ListObjectsOptions{Prefix: "reports/", Recursive: true}) {
		if o.Err != nil {
			t.Fatal(o.Err)
		}
		keys = append(keys, fmt.Sprintf("%s:%d", o.Key, o.Size))
	}
	if strings.Join(keys, ",") != "reports/q3.csv:10000" {
		t.Fatalf("list: %v", keys)
	}
	if _, err := client("wrong-secret-wrong-secret-wrong-secret-xx").StatObject(ctx, st.ID, "reports/q3.csv", minio.StatObjectOptions{}); err == nil {
		t.Fatal("a wrong secret was accepted")
	}
	if err := c.RemoveObject(ctx, st.ID, "reports/q3.csv", minio.RemoveObjectOptions{}); err != nil {
		t.Fatal(err)
	}
	if r := w.admin.Do("DELETE", "/api/v1/orgs/alpha/stores/"+st.ID+"/access-keys/"+key.Key.ID, nil); r.Status != 204 {
		t.Fatalf("revoke: %d", r.Status)
	}
	if _, err := c.StatObject(ctx, st.ID, "x", minio.StatObjectOptions{}); err == nil || !strings.Contains(err.Error(), "Access Denied") && !strings.Contains(err.Error(), "AccessDenied") && minio.ToErrorResponse(err).Code != "AccessDenied" {
		t.Fatalf("revoked key: %v", err)
	}
}
