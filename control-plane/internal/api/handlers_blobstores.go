package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"mime"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// Blob stores: an organization's object storage. The bytes are in the platform's object storage (s.Blob) under
// blob-stores/<store id>/; the database is the index, the credentials and the usage. Connecting a store to a project
// writes variables into its services; the data plane (/blob/v1, and the S3-compatible API) is in blob_dataplane.go.

const (
	maxActiveBlobKeys = 5
	blobDeletePhrase  = "delete my blob"
	blobAlnum         = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
)

var (
	blobStoreName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)
	blobPrefix    = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,31}$`)
	blobFolder    = regexp.MustCompile(`^[^/\\?#*]+(/[^/\\?#*]+)*$`)
)

func randomString(n int, alphabet string) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

func blobTokenValue(store uuid.UUID, kind string) string {
	k := "rw"
	if kind == "read_only" {
		k = "ro"
	}
	return "trf_blob_" + k + "_" + store.String() + "_" + randomString(32, blobAlnum)
}

func hashBlobToken(v string) []byte {
	h := sha256.Sum256([]byte(v))
	return h[:]
}

func newAccessKeyID() string { return "TKIA" + randomString(16, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") }

func blobKeySecretName(accessKeyID string) string { return "blobkey:" + accessKeyID }

func blobObjectKey(store uuid.UUID, pathname string) string {
	return "blob-stores/" + store.String() + "/" + pathname
}

func tokenVar(prefix, kind string) string {
	if kind == "read_only" {
		return prefix + "_READ_ONLY_TOKEN"
	}
	return prefix + "_READ_WRITE_TOKEN"
}

func s3Vars(prefix string) []string {
	return []string{prefix + "_S3_ENDPOINT", prefix + "_ACCESS_KEY_ID", prefix + "_SECRET_ACCESS_KEY"}
}

func connVars(c db.BlobConnection) []string {
	out := []string{c.Prefix + "_STORE_ID"}
	if c.Token {
		out = append(out, tokenVar(c.Prefix, c.TokenKind))
	}
	if c.S3 {
		out = append(out, s3Vars(c.Prefix)...)
	}
	return out
}

func (s *Server) s3Endpoint() string {
	if h := s.Cfg.BlobStores.S3Host; h != "" {
		return s.Cfg.PublicURL.Scheme + "://" + h
	}
	return s.Cfg.Origin() + "/s3"
}

func (s *Server) blobURL(store uuid.UUID, pathname string) string {
	base := s.Cfg.BlobStores.PublicURL
	if base == "" {
		base = s.Cfg.Origin() + "/blob/v1"
	}
	return base + "/" + store.String() + "/" + pathname
}

func errStoreNotFound() *Error {
	return titled(errNotFound("store_not_found", "This blob store does not exist, or was deleted."), "Store not found")
}

func (s *Server) storeOf(ctx context.Context, org uuid.UUID, raw string) (db.BlobStore, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return db.BlobStore{}, errStoreNotFound()
	}
	st, err := s.Store.GetBlobStore(ctx, db.GetBlobStoreParams{OrgID: org, ID: id})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return db.BlobStore{}, errStoreNotFound()
		}
		return db.BlobStore{}, err
	}
	return st, nil
}

func (s *Server) needBlob() error {
	if s.Blob == nil {
		return errUnavailable("object storage is not configured on this control plane (CP_BLOB_*)")
	}
	return nil
}

func (s *Server) blobLimits(ctx context.Context, org uuid.UUID) (entitlements.Limits, error) {
	p, err := s.plans().PlanOf(ctx, org)
	if err != nil {
		return entitlements.Limits{}, err
	}
	return p.Limits, nil
}

func connView(c db.ListBlobConnectionsRow) apigen.BlobConnection {
	bc := db.BlobConnection{ID: c.ID, Prefix: c.Prefix, Token: c.Token, TokenKind: c.TokenKind, S3: c.S3}
	out := apigen.BlobConnection{Id: c.ID.String(), ProjectId: c.ProjectID.String(), ProjectName: c.ProjectName, Prefix: c.Prefix,
		Environments: c.Environments, S3: c.S3, Vars: connVars(bc)}
	if c.Token {
		k := apigen.BlobConnectionTokenKind(c.TokenKind)
		out.TokenKind = &k
	}
	if out.Environments == nil {
		out.Environments = []string{}
	}
	return out
}

func (s *Server) storeView(ctx context.Context, st db.BlobStore) (apigen.BlobStore, error) {
	tot, err := s.Store.BlobStoreTotals(ctx, st.ID)
	if err != nil {
		return apigen.BlobStore{}, err
	}
	use, err := s.Store.BlobMonthUsage(ctx, st.ID)
	if err != nil {
		return apigen.BlobStore{}, err
	}
	l, err := s.blobLimits(ctx, st.OrgID)
	if err != nil {
		return apigen.BlobStore{}, err
	}
	conns, err := s.Store.ListBlobConnections(ctx, st.ID)
	if err != nil {
		return apigen.BlobStore{}, err
	}
	out := apigen.BlobStore{Id: st.ID.String(), Name: st.Name, Region: st.Region, S3Endpoint: s.s3Endpoint(), Access: apigen.BlobStoreAccess(st.Access),
		CreatedAt: st.CreatedAt, TokenRotatedAt: st.TokenRotatedAt, Size: tot.Size, Objects: tot.Objects, SimpleOps: use.Simple,
		AdvancedOps: use.Advanced, TransferBytes: use.Transfer, Connections: []apigen.BlobConnection{},
		Limits: apigen.BlobLimits{StorageBytes: l.Blob.StorageBytes, SimpleOps: l.Blob.SimpleOps, AdvancedOps: l.Blob.AdvancedOps, TransferBytes: l.Blob.TransferBytes}}
	for _, c := range conns {
		out.Connections = append(out.Connections, connView(c))
	}
	return out, nil
}

func (s *Server) ListBlobRegions(ctx context.Context, req apigen.ListBlobRegionsRequestObject) (apigen.ListBlobRegionsResponseObject, error) {
	if _, err := s.requireOrg(ctx, req.Org, auth.RoleViewer); err != nil {
		return nil, err
	}
	out := apigen.ListBlobRegions200JSONResponse{Items: []apigen.BlobRegion{}}
	for _, r := range s.Cfg.BlobStores.Regions {
		out.Items = append(out.Items, apigen.BlobRegion{Id: r.ID, Label: r.Label})
	}
	return out, nil
}

func (s *Server) ListBlobStores(ctx context.Context, req apigen.ListBlobStoresRequestObject) (apigen.ListBlobStoresResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListBlobStores(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	l, err := s.blobLimits(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	lim := l.BlobStores
	out := apigen.ListBlobStores200JSONResponse{Items: []apigen.BlobStore{}, Limit: &lim}
	for _, st := range rows {
		v, err := s.storeView(ctx, st)
		if err != nil {
			return nil, err
		}
		if req.Params.Project != nil && *req.Params.Project != "" && !slices.ContainsFunc(v.Connections, func(c apigen.BlobConnection) bool { return c.ProjectId == *req.Params.Project }) {
			continue
		}
		out.Items = append(out.Items, v)
	}
	return out, nil
}

func (s *Server) GetBlobStore(ctx context.Context, req apigen.GetBlobStoreRequestObject) (apigen.GetBlobStoreResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	st, err := s.storeOf(ctx, a.Org.ID, req.StoreId)
	if err != nil {
		return nil, err
	}
	v, err := s.storeView(ctx, st)
	if err != nil {
		return nil, err
	}
	return apigen.GetBlobStore200JSONResponse(v), nil
}

func (s *Server) CreateBlobStore(ctx context.Context, req apigen.CreateBlobStoreRequestObject) (apigen.CreateBlobStoreResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	if err := s.needBlob(); err != nil {
		return nil, err
	}
	b := req.Body
	name := strings.TrimSpace(b.Name)
	if !blobStoreName.MatchString(name) {
		return nil, titled(errBadRequest("bad_name", "Use up to 32 letters, numbers, - and _, starting with a letter or number."), "Bad name")
	}
	if !slices.ContainsFunc(s.Cfg.BlobStores.Regions, func(r config.BlobRegion) bool { return r.ID == b.Region }) {
		return nil, titled(errBadRequest("bad_region", "Pick one of the regions offered."), "Bad region")
	}
	if b.Access != "private" && b.Access != "public" {
		return nil, titled(errBadRequest("bad_access", "Access is private or public."), "Bad access")
	}
	l, err := s.blobLimits(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	var row db.BlobStore
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if err := q.LockBlobStores(ctx, a.Org.ID); err != nil {
			return err
		}
		n, err := q.CountBlobStores(ctx, a.Org.ID)
		if err != nil {
			return err
		}
		if lim := l.BlobStores; lim >= 0 && n >= int64(lim) {
			word := "s"
			if lim == 1 {
				word = ""
			}
			return titled(errConflict("plan_limit", fmt.Sprintf("Your plan allows %d blob store%s.", lim, word)), "Limit reached")
		}
		row, err = q.InsertBlobStore(ctx, db.InsertBlobStoreParams{OrgID: a.Org.ID, Name: name, Region: b.Region, Access: string(b.Access)})
		if err != nil {
			if isUniqueViolation(err, "blob_stores_name") {
				return titled(errConflict("name_taken", "A store called "+name+" already exists."), "Name taken")
			}
			return err
		}
		if b.Connect != nil && b.Connect.ProjectId != "" {
			if _, err := s.connect(ctx, q, a, row, *b.Connect); err != nil {
				return err
			}
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "blob.created", "store", row.ID.String(), map[string]any{"name": name})
	})
	if err != nil {
		return nil, err
	}
	v, err := s.storeView(ctx, row)
	if err != nil {
		return nil, err
	}
	return apigen.CreateBlobStore201JSONResponse(v), nil
}

func (s *Server) UpdateBlobStore(ctx context.Context, req apigen.UpdateBlobStoreRequestObject) (apigen.UpdateBlobStoreResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	st, err := s.storeOf(ctx, a.Org.ID, req.StoreId)
	if err != nil {
		return nil, err
	}
	b := req.Body
	if b.Name == nil && b.Access == nil {
		return nil, titled(errBadRequest("nothing_to_change", "Send a name, an access, or both."), "Nothing to change")
	}
	arg := db.UpdateBlobStoreParams{OrgID: a.Org.ID, ID: st.ID}
	if b.Name != nil {
		name := strings.TrimSpace(*b.Name)
		if !blobStoreName.MatchString(name) {
			return nil, titled(errBadRequest("bad_name", "Use up to 32 letters, numbers, - and _, starting with a letter or number."), "Bad name")
		}
		arg.Name = &name
	}
	if b.Access != nil {
		if *b.Access != "private" && *b.Access != "public" {
			return nil, titled(errBadRequest("bad_access", "Access is private or public."), "Bad access")
		}
		acc := string(*b.Access)
		arg.Access = &acc
	}
	var row db.BlobStore
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		var err error
		if row, err = q.UpdateBlobStore(ctx, arg); err != nil {
			if isUniqueViolation(err, "blob_stores_name") {
				return titled(errConflict("name_taken", "A store called "+*arg.Name+" already exists."), "Name taken")
			}
			return err
		}
		if arg.Access != nil && *arg.Access != st.Access {
			return s.audit(ctx, q, a.Org.ID, a.P, "blob.access_changed", "store", st.ID.String(), map[string]any{"access": *arg.Access})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	v, err := s.storeView(ctx, row)
	if err != nil {
		return nil, err
	}
	return apigen.UpdateBlobStore200JSONResponse(v), nil
}

func (s *Server) DeleteBlobStore(ctx context.Context, req apigen.DeleteBlobStoreRequestObject) (apigen.DeleteBlobStoreResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	st, err := s.storeOf(ctx, a.Org.ID, req.StoreId)
	if err != nil {
		return nil, err
	}
	if c := req.Body.Confirm; len(c) != 2 || c[0] != st.Name || c[1] != blobDeletePhrase {
		return nil, titled(errBadRequest("not_confirmed", `Send the store name and "`+blobDeletePhrase+`" as confirm.`), "Not confirmed")
	}
	objects, err := s.Store.ListBlobObjects(ctx, db.ListBlobObjectsParams{StoreID: st.ID, Prefix: ""})
	if err != nil {
		return nil, err
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		conns, err := q.ListBlobConnections(ctx, st.ID)
		if err != nil {
			return err
		}
		for _, c := range conns {
			if err := s.dropConnection(ctx, q, a.Org.ID, c); err != nil {
				return err
			}
		}
		if _, err := q.DeleteBlobStore(ctx, db.DeleteBlobStoreParams{OrgID: a.Org.ID, ID: st.ID}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "blob.deleted", "store", st.ID.String(), map[string]any{"name": st.Name, "objects": len(objects)})
	})
	if err != nil {
		return nil, err
	}
	if s.Blob != nil {
		go s.removeBlobBytes(st.ID, objects) //nolint:gosec // the bytes go after the answer; the request is over by then
	}
	return apigen.DeleteBlobStore204Response{}, nil
}

// removeBlobBytes deletes a deleted store's bytes from object storage, after its rows are gone.
func (s *Server) removeBlobBytes(store uuid.UUID, objects []db.BlobObject) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	for _, o := range objects {
		if err := s.Blob.Delete(ctx, blobObjectKey(store, o.Pathname)); err != nil {
			s.Log.WarnContext(ctx, "delete a blob store's bytes", "store_id", store, "err", err)
			return
		}
	}
}

// ------------------------------------------------------------------------------------------------- connections

// connTargets are the service environments a connection writes to: the project's, in its environments.
func connTargets(ctx context.Context, q *db.Queries, project uuid.UUID, envs []string) ([]db.ProjectServiceEnvsRow, error) {
	all, err := q.ProjectServiceEnvs(ctx, project)
	if err != nil {
		return nil, err
	}
	var out []db.ProjectServiceEnvsRow
	for _, se := range all {
		if slices.Contains(envs, se.EnvironmentName) {
			out = append(out, se)
		}
	}
	return out, nil
}

// putVars writes variables (name → value, secret or not) into every target, refusing a name already set there.
func (s *Server) putVars(ctx context.Context, q *db.Queries, org uuid.UUID, targets []db.ProjectServiceEnvsRow, vars [][3]string, ignore []string) error {
	for _, se := range targets {
		have, err := q.ListEnvVars(ctx, db.ListEnvVarsParams{OrgID: org, ServiceEnvID: se.ID})
		if err != nil {
			return err
		}
		for _, v := range vars {
			if slices.ContainsFunc(have, func(e db.EnvVar) bool { return e.Key == v[0] }) && !slices.Contains(ignore, v[0]) {
				return titled(errConflict("name_taken", fmt.Sprintf("%s is already set on %s (%s). Pick another prefix.", v[0], se.ServiceName, se.EnvironmentName)), "Name already used")
			}
		}
	}
	for _, se := range targets {
		for _, v := range vars {
			sealed, err := s.Vault.Seal(ctx, org, se.ID, v[0], []byte(v[1]))
			if err != nil {
				return err
			}
			if err := q.UpsertEnvVar(ctx, db.UpsertEnvVarParams{OrgID: org, ServiceEnvID: se.ID, Key: v[0], ValueEnc: sealed, IsSecret: v[2] == "secret"}); err != nil {
				return err
			}
		}
		if _, err := q.BumpEnvVersion(ctx, db.BumpEnvVersionParams{OrgID: org, ID: se.ID}); err != nil {
			return err
		}
	}
	return nil
}

func dropVars(ctx context.Context, q *db.Queries, org uuid.UUID, targets []db.ProjectServiceEnvsRow, keys []string) error {
	for _, se := range targets {
		for _, k := range keys {
			if _, err := q.DeleteEnvVar(ctx, db.DeleteEnvVarParams{OrgID: org, ServiceEnvID: se.ID, Key: k}); err != nil {
				return err
			}
		}
		if _, err := q.BumpEnvVersion(ctx, db.BumpEnvVersionParams{OrgID: org, ID: se.ID}); err != nil {
			return err
		}
	}
	return nil
}

// newBlobKey makes an S3 access key; it returns its row and the secret.
func (s *Server) newBlobKey(ctx context.Context, q *db.Queries, st db.BlobStore, name string, conn uuid.NullUUID) (db.BlobKey, string, error) {
	n, err := q.CountActiveBlobKeys(ctx, st.ID)
	if err != nil {
		return db.BlobKey{}, "", err
	}
	if n >= maxActiveBlobKeys {
		return db.BlobKey{}, "", titled(errConflict("too_many_keys", fmt.Sprintf("A store may have %d active access keys. Revoke one first.", maxActiveBlobKeys)), "Too many keys")
	}
	id, secret := newAccessKeyID(), randomString(40, blobAlnum)
	sealed, err := s.Vault.Seal(ctx, st.OrgID, uuid.Nil, blobKeySecretName(id), []byte(secret))
	if err != nil {
		return db.BlobKey{}, "", err
	}
	row, err := q.InsertBlobKey(ctx, db.InsertBlobKeyParams{StoreID: st.ID, OrgID: st.OrgID, Name: name, AccessKeyID: id, SecretEnc: sealed,
		Hint: secret[len(secret)-4:], ConnectionID: conn})
	return row, secret, err
}

func (s *Server) newBlobToken(ctx context.Context, q *db.Queries, st db.BlobStore, name, kind string, expires *time.Time, conn uuid.NullUUID) (db.BlobToken, string, error) {
	v := blobTokenValue(st.ID, kind)
	row, err := q.InsertBlobToken(ctx, db.InsertBlobTokenParams{StoreID: st.ID, OrgID: st.OrgID, Name: name, Kind: kind, TokenHash: hashBlobToken(v),
		Hint: v[len(v)-4:], ExpiresAt: expires, ConnectionID: conn})
	return row, v, err
}

// connect connects a store to a project: its credentials, and the variables in its services.
func (s *Server) connect(ctx context.Context, q *db.Queries, a *orgAccess, st db.BlobStore, in apigen.BlobConnectionInput) (db.BlobConnection, error) {
	if err := s.needVault(); err != nil {
		return db.BlobConnection{}, err
	}
	pid, err := uuid.Parse(in.ProjectId)
	if err != nil {
		return db.BlobConnection{}, titled(errBadRequest("bad_project", "That project does not exist."), "Pick a project")
	}
	pr, err := q.GetProject(ctx, db.GetProjectParams{OrgID: a.Org.ID, ID: pid})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return db.BlobConnection{}, titled(errBadRequest("bad_project", "That project does not exist."), "Pick a project")
		}
		return db.BlobConnection{}, err
	}
	prefix := in.Prefix
	if !blobPrefix.MatchString(prefix) {
		return db.BlobConnection{}, titled(errBadRequest("bad_prefix", "Use capital letters, numbers and _, starting with a letter (like BLOB or ASSETS)."), "Bad prefix")
	}
	kind := "read_write"
	if in.TokenKind != nil {
		kind = string(*in.TokenKind)
		if kind != "read_write" && kind != "read_only" {
			return db.BlobConnection{}, titled(errBadRequest("bad_kind", "A token is read_write or read_only."), "Bad token kind")
		}
	}
	all, err := q.ProjectEnvironmentNames(ctx, pid)
	if err != nil {
		return db.BlobConnection{}, err
	}
	envs := all
	if in.Environments != nil {
		envs = *in.Environments
		if len(envs) == 0 || slices.ContainsFunc(envs, func(e string) bool { return !slices.Contains(all, e) }) {
			return db.BlobConnection{}, titled(errBadRequest("bad_environments", "Choose at least one environment of the project."), "Pick environments")
		}
	}
	token := in.Token == nil || *in.Token
	s3 := in.S3 != nil && *in.S3
	if s3 && !a.Role.AtLeast(auth.RoleAdmin) {
		return db.BlobConnection{}, errForbidden("forbidden", "connecting with S3 credentials needs the admin role")
	}
	c, err := q.InsertBlobConnection(ctx, db.InsertBlobConnectionParams{StoreID: st.ID, OrgID: a.Org.ID, ProjectID: pid, Prefix: prefix,
		Environments: envs, Token: token, TokenKind: kind, S3: s3})
	if err != nil {
		if isUniqueViolation(err, "blob_connections_store_id_project_id_key") {
			return db.BlobConnection{}, titled(errConflict("already_connected", st.Name+" is already connected to "+pr.FullName+"."), "Already connected")
		}
		return db.BlobConnection{}, err
	}
	conn := uuid.NullUUID{UUID: c.ID, Valid: true}
	vars := [][3]string{{prefix + "_STORE_ID", st.ID.String(), ""}}
	if token {
		_, v, err := s.newBlobToken(ctx, q, st, pr.FullName, kind, nil, conn)
		if err != nil {
			return db.BlobConnection{}, err
		}
		vars = append(vars, [3]string{tokenVar(prefix, kind), v, "secret"})
	}
	if s3 {
		k, secret, err := s.newBlobKey(ctx, q, st, pr.FullName, conn)
		if err != nil {
			return db.BlobConnection{}, err
		}
		names := s3Vars(prefix)
		vars = append(vars, [3]string{names[0], s.s3Endpoint(), ""}, [3]string{names[1], k.AccessKeyID, ""}, [3]string{names[2], secret, "secret"})
	}
	targets, err := connTargets(ctx, q, pid, envs)
	if err != nil {
		return db.BlobConnection{}, err
	}
	return c, s.putVars(ctx, q, a.Org.ID, targets, vars, nil)
}

// dropConnection takes a connection's variables away and revokes the credentials it made.
func (s *Server) dropConnection(ctx context.Context, q *db.Queries, org uuid.UUID, c db.ListBlobConnectionsRow) error {
	targets, err := connTargets(ctx, q, c.ProjectID, c.Environments)
	if err != nil {
		return err
	}
	if err := dropVars(ctx, q, org, targets, connVars(db.BlobConnection{Prefix: c.Prefix, Token: c.Token, TokenKind: c.TokenKind, S3: c.S3})); err != nil {
		return err
	}
	if err := q.RevokeConnectionTokens(ctx, uuid.NullUUID{UUID: c.ID, Valid: true}); err != nil {
		return err
	}
	if err := q.RevokeConnectionKeys(ctx, uuid.NullUUID{UUID: c.ID, Valid: true}); err != nil {
		return err
	}
	return q.DeleteBlobConnection(ctx, c.ID)
}

func (s *Server) ConnectBlobStore(ctx context.Context, req apigen.ConnectBlobStoreRequestObject) (apigen.ConnectBlobStoreResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	st, err := s.storeOf(ctx, a.Org.ID, req.StoreId)
	if err != nil {
		return nil, err
	}
	var row db.GetBlobConnectionRow
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		c, err := s.connect(ctx, q, a, st, *req.Body)
		if err != nil {
			return err
		}
		if row, err = q.GetBlobConnection(ctx, db.GetBlobConnectionParams{StoreID: st.ID, ID: c.ID}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "blob.connected", "store", st.ID.String(), map[string]any{"project_id": c.ProjectID})
	})
	if err != nil {
		return nil, err
	}
	return apigen.ConnectBlobStore201JSONResponse(connView(db.ListBlobConnectionsRow(row))), nil
}

func (s *Server) connectionOf(ctx context.Context, storeID uuid.UUID, raw string) (db.GetBlobConnectionRow, error) {
	notFound := titled(errNotFound("connection_not_found", "This connection does not exist."), "Connection not found")
	id, err := uuid.Parse(raw)
	if err != nil {
		return db.GetBlobConnectionRow{}, notFound
	}
	c, err := s.Store.GetBlobConnection(ctx, db.GetBlobConnectionParams{StoreID: storeID, ID: id})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return db.GetBlobConnectionRow{}, notFound
		}
		return db.GetBlobConnectionRow{}, err
	}
	return c, nil
}

func (s *Server) RenameBlobConnection(ctx context.Context, req apigen.RenameBlobConnectionRequestObject) (apigen.RenameBlobConnectionResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	st, err := s.storeOf(ctx, a.Org.ID, req.StoreId)
	if err != nil {
		return nil, err
	}
	c, err := s.connectionOf(ctx, st.ID, req.ConnectionId)
	if err != nil {
		return nil, err
	}
	prefix := req.Body.Prefix
	if !blobPrefix.MatchString(prefix) {
		return nil, titled(errBadRequest("bad_prefix", "Use capital letters, numbers and _, starting with a letter (like BLOB or ASSETS)."), "Bad prefix")
	}
	if prefix == c.Prefix {
		return apigen.RenameBlobConnection200JSONResponse(connView(db.ListBlobConnectionsRow(c))), nil
	}
	if err := s.needVault(); err != nil {
		return nil, err
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		targets, err := connTargets(ctx, q, c.ProjectID, c.Environments)
		if err != nil {
			return err
		}
		old := db.BlobConnection{Prefix: c.Prefix, Token: c.Token, TokenKind: c.TokenKind, S3: c.S3}
		// The values move with the names: read them from one target, where they all are.
		values := map[string]string{}
		if len(targets) > 0 {
			have, err := q.ListEnvVars(ctx, db.ListEnvVarsParams{OrgID: a.Org.ID, ServiceEnvID: targets[0].ID})
			if err != nil {
				return err
			}
			for _, e := range have {
				if slices.Contains(connVars(old), e.Key) {
					v, err := s.Vault.Open(ctx, a.Org.ID, targets[0].ID, e.Key, e.ValueEnc)
					if err != nil {
						return err
					}
					values[e.Key] = string(v)
				}
			}
		}
		renamed := db.BlobConnection{Prefix: prefix, Token: c.Token, TokenKind: c.TokenKind, S3: c.S3}
		var vars [][3]string
		for i, k := range connVars(renamed) {
			secret := ""
			if strings.HasSuffix(k, "_TOKEN") || strings.HasSuffix(k, "_SECRET_ACCESS_KEY") {
				secret = "secret"
			}
			vars = append(vars, [3]string{k, values[connVars(old)[i]], secret})
		}
		if err := dropVars(ctx, q, a.Org.ID, targets, connVars(old)); err != nil {
			return err
		}
		if err := s.putVars(ctx, q, a.Org.ID, targets, vars, connVars(old)); err != nil {
			return err
		}
		return q.SetBlobConnectionPrefix(ctx, db.SetBlobConnectionPrefixParams{ID: c.ID, Prefix: prefix})
	})
	if err != nil {
		return nil, err
	}
	c.Prefix = prefix
	return apigen.RenameBlobConnection200JSONResponse(connView(db.ListBlobConnectionsRow(c))), nil
}

func (s *Server) DisconnectBlobStore(ctx context.Context, req apigen.DisconnectBlobStoreRequestObject) (apigen.DisconnectBlobStoreResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	st, err := s.storeOf(ctx, a.Org.ID, req.StoreId)
	if err != nil {
		return nil, err
	}
	c, err := s.connectionOf(ctx, st.ID, req.ConnectionId)
	if err != nil {
		return nil, err
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if err := s.dropConnection(ctx, q, a.Org.ID, db.ListBlobConnectionsRow(c)); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "blob.disconnected", "store", st.ID.String(), map[string]any{"project_id": c.ProjectID})
	})
	if err != nil {
		return nil, err
	}
	return apigen.DisconnectBlobStore204Response{}, nil
}

func (s *Server) RotateBlobCredentials(ctx context.Context, req apigen.RotateBlobCredentialsRequestObject) (apigen.RotateBlobCredentialsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	st, err := s.storeOf(ctx, a.Org.ID, req.StoreId)
	if err != nil {
		return nil, err
	}
	days := 0
	if req.Body != nil && req.Body.DelayDays != nil {
		days = *req.Body.DelayDays
	}
	if days < 0 || days > 30 {
		return nil, titled(errBadRequest("bad_delay", "The old token can stay valid for 0 to 30 days."), "Bad delay")
	}
	if err := s.needVault(); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	until := now.Add(time.Duration(days) * 24 * time.Hour)
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		conns, err := q.ListBlobConnections(ctx, st.ID)
		if err != nil {
			return err
		}
		for _, c := range conns {
			if !c.Token {
				continue
			}
			cid := uuid.NullUUID{UUID: c.ID, Valid: true}
			if err := q.ExpireConnectionTokens(ctx, db.ExpireConnectionTokensParams{ConnectionID: cid, Until: until}); err != nil {
				return err
			}
			_, v, err := s.newBlobToken(ctx, q, st, c.ProjectName, c.TokenKind, nil, cid)
			if err != nil {
				return err
			}
			targets, err := connTargets(ctx, q, c.ProjectID, c.Environments)
			if err != nil {
				return err
			}
			name := tokenVar(c.Prefix, c.TokenKind)
			if err := s.putVars(ctx, q, a.Org.ID, targets, [][3]string{{name, v, "secret"}}, []string{name}); err != nil {
				return err
			}
		}
		if err := q.SetBlobRotated(ctx, st.ID); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "blob.rotated", "store", st.ID.String(), map[string]any{"delay_days": days})
	})
	if err != nil {
		return nil, err
	}
	out := apigen.RotateBlobCredentials200JSONResponse{RotatedAt: now}
	if days > 0 {
		out.OldTokenValidUntil = &until
	}
	return out, nil
}

// ------------------------------------------------------------------------------------------------- credentials

func tokenStatus(revoked, expires *time.Time) string {
	if revoked != nil || (expires != nil && !expires.After(time.Now())) {
		return "revoked"
	}
	return "active"
}

func (s *Server) ListBlobCredentials(ctx context.Context, req apigen.ListBlobCredentialsRequestObject) (apigen.ListBlobCredentialsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	st, err := s.storeOf(ctx, a.Org.ID, req.StoreId)
	if err != nil {
		return nil, err
	}
	conns, err := s.Store.ListBlobConnections(ctx, st.ID)
	if err != nil {
		return nil, err
	}
	projectOf := func(c uuid.NullUUID) (*string, *string) {
		if !c.Valid {
			return nil, nil
		}
		id := c.UUID.String()
		for _, x := range conns {
			if x.ID == c.UUID {
				return &id, &x.ProjectName
			}
		}
		return &id, nil
	}
	keys, err := s.Store.ListBlobKeys(ctx, st.ID)
	if err != nil {
		return nil, err
	}
	toks, err := s.Store.ListBlobTokens(ctx, st.ID)
	if err != nil {
		return nil, err
	}
	out := apigen.ListBlobCredentials200JSONResponse{AccessKeys: []apigen.BlobAccessKey{}, Tokens: []apigen.BlobToken{}}
	for _, k := range keys {
		cid, pname := projectOf(k.ConnectionID)
		out.AccessKeys = append(out.AccessKeys, apigen.BlobAccessKey{Id: k.ID.String(), Name: k.Name, AccessKeyId: k.AccessKeyID, SecretHint: k.Hint,
			CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt, Status: apigen.BlobAccessKeyStatus(tokenStatus(k.RevokedAt, nil)), ConnectionId: cid, ProjectName: pname})
	}
	for _, t := range toks {
		cid, pname := projectOf(t.ConnectionID)
		out.Tokens = append(out.Tokens, blobTokenView(t, cid, pname))
	}
	return out, nil
}

func blobTokenView(t db.BlobToken, cid, pname *string) apigen.BlobToken {
	return apigen.BlobToken{Id: t.ID.String(), Name: t.Name, Kind: apigen.BlobTokenKind(t.Kind), Hint: t.Hint, CreatedAt: t.CreatedAt,
		ExpiresAt: t.ExpiresAt, LastUsedAt: t.LastUsedAt, Status: apigen.BlobTokenStatus(tokenStatus(t.RevokedAt, t.ExpiresAt)), ConnectionId: cid, ProjectName: pname}
}

func (s *Server) CreateBlobAccessKey(ctx context.Context, req apigen.CreateBlobAccessKeyRequestObject) (apigen.CreateBlobAccessKeyResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	st, err := s.storeOf(ctx, a.Org.ID, req.StoreId)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.Body.Name)
	if name == "" || len(name) > 64 {
		return nil, titled(errBadRequest("bad_name", "Give the key a name of up to 64 characters."), "Bad name")
	}
	if err := s.needVault(); err != nil {
		return nil, err
	}
	var k db.BlobKey
	var secret string
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if err := q.LockBlobStores(ctx, a.Org.ID); err != nil {
			return err
		}
		var err error
		if k, secret, err = s.newBlobKey(ctx, q, st, name, uuid.NullUUID{}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "blob.key_created", "store", st.ID.String(), map[string]any{"name": name})
	})
	if err != nil {
		return nil, err
	}
	return apigen.CreateBlobAccessKey201JSONResponse{SecretAccessKey: secret, Key: apigen.BlobAccessKey{Id: k.ID.String(), Name: k.Name,
		AccessKeyId: k.AccessKeyID, SecretHint: k.Hint, CreatedAt: k.CreatedAt, Status: "active"}}, nil
}

func (s *Server) RevokeBlobAccessKey(ctx context.Context, req apigen.RevokeBlobAccessKeyRequestObject) (apigen.RevokeBlobAccessKeyResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	st, err := s.storeOf(ctx, a.Org.ID, req.StoreId)
	if err != nil {
		return nil, err
	}
	notFound := titled(errNotFound("key_not_found", "This access key does not exist."), "Access key not found")
	id, err := uuid.Parse(req.KeyId)
	if err != nil {
		return nil, notFound
	}
	k, err := s.Store.GetBlobKey(ctx, db.GetBlobKeyParams{StoreID: st.ID, ID: id})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil, notFound
		}
		return nil, err
	}
	if k.RevokedAt != nil {
		return nil, titled(errConflict("already_revoked", "That key was revoked before."), "Already revoked")
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if _, err := q.RevokeBlobKey(ctx, db.RevokeBlobKeyParams{StoreID: st.ID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "blob.key_revoked", "store", st.ID.String(), map[string]any{"name": k.Name})
	})
	if err != nil {
		return nil, err
	}
	return apigen.RevokeBlobAccessKey204Response{}, nil
}

func (s *Server) CreateBlobToken(ctx context.Context, req apigen.CreateBlobTokenRequestObject) (apigen.CreateBlobTokenResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	st, err := s.storeOf(ctx, a.Org.ID, req.StoreId)
	if err != nil {
		return nil, err
	}
	b := req.Body
	kind := string(b.Kind)
	if kind != "read_write" && kind != "read_only" {
		return nil, titled(errBadRequest("bad_kind", "A token is read_write or read_only."), "Bad kind")
	}
	var expires *time.Time
	if d := b.ExpiresInDays; d != nil {
		if *d < 1 || *d > 365 {
			return nil, titled(errBadRequest("bad_expiry", "A token lasts 1 to 365 days, or does not expire."), "Bad expiry")
		}
		t := time.Now().UTC().Add(time.Duration(*d) * 24 * time.Hour)
		expires = &t
	}
	name := ""
	if b.Name != nil {
		name = strings.TrimSpace(*b.Name)
	}
	if name == "" {
		name = "Read-write token"
		if kind == "read_only" {
			name = "Read-only token"
		}
	}
	if len(name) > 64 {
		return nil, titled(errBadRequest("bad_name", "A name has at most 64 characters."), "Bad name")
	}
	var t db.BlobToken
	var value string
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		var err error
		if t, value, err = s.newBlobToken(ctx, q, st, name, kind, expires, uuid.NullUUID{}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "blob.token_created", "store", st.ID.String(), map[string]any{"name": name, "kind": kind})
	})
	if err != nil {
		return nil, err
	}
	return apigen.CreateBlobToken201JSONResponse{Token: blobTokenView(t, nil, nil), Value: value}, nil
}

func (s *Server) RevokeBlobToken(ctx context.Context, req apigen.RevokeBlobTokenRequestObject) (apigen.RevokeBlobTokenResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	st, err := s.storeOf(ctx, a.Org.ID, req.StoreId)
	if err != nil {
		return nil, err
	}
	notFound := titled(errNotFound("token_not_found", "This token does not exist."), "Token not found")
	id, err := uuid.Parse(req.TokenId)
	if err != nil {
		return nil, notFound
	}
	t, err := s.Store.GetBlobToken(ctx, db.GetBlobTokenParams{StoreID: st.ID, ID: id})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil, notFound
		}
		return nil, err
	}
	if t.RevokedAt != nil {
		return nil, titled(errConflict("already_revoked", "That token was revoked before."), "Already revoked")
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if _, err := q.RevokeBlobToken(ctx, db.RevokeBlobTokenParams{StoreID: st.ID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "blob.token_revoked", "store", st.ID.String(), map[string]any{"name": t.Name})
	})
	if err != nil {
		return nil, err
	}
	return apigen.RevokeBlobToken204Response{}, nil
}

func (s *Server) IssueBlobEnvLocal(ctx context.Context, req apigen.IssueBlobEnvLocalRequestObject) (apigen.IssueBlobEnvLocalResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	st, err := s.storeOf(ctx, a.Org.ID, req.StoreId)
	if err != nil {
		return nil, err
	}
	b := req.Body
	if !blobPrefix.MatchString(b.Prefix) {
		return nil, titled(errBadRequest("bad_prefix", "Use capital letters, numbers and _, starting with a letter (like BLOB or ASSETS)."), "Bad prefix")
	}
	kind := string(b.TokenKind)
	if kind != "read_write" && kind != "read_only" {
		return nil, titled(errBadRequest("bad_kind", "A token is read_write or read_only."), "Bad kind")
	}
	s3 := b.S3 != nil && *b.S3
	if s3 {
		if !a.Role.AtLeast(auth.RoleAdmin) {
			return nil, errForbidden("forbidden", "S3 credentials need the admin role")
		}
		if err := s.needVault(); err != nil {
			return nil, err
		}
	}
	type kv struct {
		Key, Value string
		Secret     bool
	}
	vars := []kv{{b.Prefix + "_STORE_ID", st.ID.String(), false}}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		_, v, err := s.newBlobToken(ctx, q, st, ".env.local", kind, nil, uuid.NullUUID{})
		if err != nil {
			return err
		}
		vars = append(vars, kv{tokenVar(b.Prefix, kind), v, true})
		if s3 {
			k, secret, err := s.newBlobKey(ctx, q, st, ".env.local", uuid.NullUUID{})
			if err != nil {
				return err
			}
			names := s3Vars(b.Prefix)
			vars = append(vars, kv{names[0], s.s3Endpoint(), false}, kv{names[1], k.AccessKeyID, false}, kv{names[2], secret, true})
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "blob.env_local", "store", st.ID.String(), map[string]any{"kind": kind, "s3": s3})
	})
	if err != nil {
		return nil, err
	}
	out := apigen.IssueBlobEnvLocal201JSONResponse{}
	var content strings.Builder
	for _, v := range vars {
		out.Vars = append(out.Vars, struct {
			Key    string `json:"key"`
			Secret bool   `json:"secret"`
			Value  string `json:"value"`
		}{Key: v.Key, Secret: v.Secret, Value: v.Value})
		content.WriteString(v.Key + "=" + v.Value + "\n")
	}
	out.Content = content.String()
	return out, nil
}

// ------------------------------------------------------------------------------------------------- objects

func (s *Server) objectView(store uuid.UUID, o db.BlobObject) apigen.BlobObject {
	return apigen.BlobObject{Pathname: o.Pathname, Size: o.Size, ContentType: o.ContentType, UploadedAt: o.UploadedAt, Url: s.blobURL(store, o.Pathname)}
}

// listing is the folders and objects directly under prefix, filtered by q.
func (s *Server) listing(ctx context.Context, store uuid.UUID, prefix, q string) (apigen.BlobListing, error) {
	rows, err := s.Store.ListBlobObjects(ctx, db.ListBlobObjectsParams{StoreID: store, Prefix: prefix})
	if err != nil {
		return apigen.BlobListing{}, err
	}
	needle := strings.ToLower(q)
	keep := func(x string) bool { return needle == "" || strings.Contains(strings.ToLower(x), needle) }
	out := apigen.BlobListing{Prefix: prefix, Folders: []string{}, Items: []apigen.BlobObject{}}
	seen := map[string]bool{}
	for _, o := range rows {
		if o.Pathname == prefix {
			continue
		}
		rest := strings.TrimPrefix(o.Pathname, prefix)
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			f := prefix + rest[:i+1]
			if !seen[f] && keep(f) {
				seen[f] = true
				out.Folders = append(out.Folders, f)
			}
			continue
		}
		v := s.objectView(store, o)
		if keep(o.Pathname) || keep(v.Url) {
			out.Items = append(out.Items, v)
		}
	}
	return out, nil
}

func (s *Server) countBlob(ctx context.Context, st db.BlobStore, simple, advanced, in, out int64) {
	if err := s.Store.CountBlobUsage(ctx, db.CountBlobUsageParams{StoreID: st.ID, OrgID: st.OrgID, Simple: simple, Advanced: advanced, TransferIn: in, TransferOut: out}); err != nil {
		s.Log.WarnContext(ctx, "count blob usage", "store_id", st.ID, "err", err)
	}
}

func (s *Server) ListBlobs(ctx context.Context, req apigen.ListBlobsRequestObject) (apigen.ListBlobsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	st, err := s.storeOf(ctx, a.Org.ID, req.StoreId)
	if err != nil {
		return nil, err
	}
	prefix, q := "", ""
	if req.Params.Prefix != nil {
		prefix = *req.Params.Prefix
	}
	if req.Params.Q != nil {
		q = *req.Params.Q
	}
	out, err := s.listing(ctx, st.ID, prefix, q)
	if err != nil {
		return nil, err
	}
	s.countBlob(ctx, st, 1, 0, 0, 0)
	return apigen.ListBlobs200JSONResponse(out), nil
}

// cleanPathname checks an object's name: no leading slash, not a folder, at most 512 characters.
func cleanPathname(p string) (string, bool) {
	p = strings.TrimLeft(p, "/")
	if p == "" || strings.HasSuffix(p, "/") || len(p) > 512 || strings.Contains(p, "\x00") || strings.Contains("/"+p+"/", "/../") || strings.Contains("/"+p+"/", "/./") {
		return "", false
	}
	return p, true
}

// storePut stores an object's bytes and records it, within the plan's storage; size is -1 when unknown.
func (s *Server) storePut(ctx context.Context, st db.BlobStore, pathname, contentType string, body io.Reader) (db.BlobObject, error) {
	l, err := s.blobLimits(ctx, st.OrgID)
	if err != nil {
		return db.BlobObject{}, err
	}
	tot, err := s.Store.BlobStoreTotals(ctx, st.ID)
	if err != nil {
		return db.BlobObject{}, err
	}
	var existing int64
	if o, err := s.Store.GetBlobObject(ctx, db.GetBlobObjectParams{StoreID: st.ID, Pathname: pathname}); err == nil {
		existing = o.Size
	}
	room := l.Blob.StorageBytes - tot.Size + existing
	if l.Blob.StorageBytes >= 0 && room <= 0 {
		return db.BlobObject{}, titled(errConflict("store_full", "This store is full for your plan."), "Out of space")
	}
	if l.Blob.StorageBytes < 0 {
		room = 5 << 30
	}
	counter := &countingReader{r: body}
	if err := s.Blob.Put(ctx, blobObjectKey(st.ID, pathname), counter, room); err != nil {
		if counter.n >= room {
			return db.BlobObject{}, titled(errConflict("store_full", "This store is full for your plan."), "Out of space")
		}
		return db.BlobObject{}, err
	}
	if contentType == "" {
		contentType = mime.TypeByExtension(path.Ext(pathname))
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	o, err := s.Store.UpsertBlobObject(ctx, db.UpsertBlobObjectParams{StoreID: st.ID, Pathname: pathname, Size: counter.n, ContentType: contentType})
	if err != nil {
		return db.BlobObject{}, err
	}
	s.countBlob(ctx, st, 0, 1, counter.n, 0)
	return o, nil
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func (s *Server) PutBlob(ctx context.Context, req apigen.PutBlobRequestObject) (apigen.PutBlobResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	st, err := s.storeOf(ctx, a.Org.ID, req.StoreId)
	if err != nil {
		return nil, err
	}
	if err := s.needBlob(); err != nil {
		return nil, err
	}
	badPath := titled(errBadRequest("bad_path", "Give the blob a name, like images/logo.png."), "Bad path")
	if req.JSONBody != nil {
		// The metadata form records an object without bytes (an empty one, of the size given for the listing).
		p, ok := cleanPathname(req.JSONBody.Pathname)
		if !ok {
			return nil, badPath
		}
		if req.JSONBody.Size < 0 {
			return nil, titled(errBadRequest("bad_size", "A size is zero or more bytes."), "Bad size")
		}
		ct := ""
		if req.JSONBody.ContentType != nil {
			ct = *req.JSONBody.ContentType
		}
		o, err := s.storePut(ctx, st, p, ct, strings.NewReader(""))
		if err != nil {
			return nil, err
		}
		if o, err = s.Store.UpsertBlobObject(ctx, db.UpsertBlobObjectParams{StoreID: st.ID, Pathname: p, Size: req.JSONBody.Size, ContentType: o.ContentType}); err != nil {
			return nil, err
		}
		return apigen.PutBlob201JSONResponse(s.objectView(st.ID, o)), nil
	}
	if req.Params.Pathname == nil {
		return nil, badPath
	}
	p, ok := cleanPathname(*req.Params.Pathname)
	if !ok || req.Body == nil {
		return nil, badPath
	}
	ct := ""
	if req.Params.ContentType != nil {
		ct = *req.Params.ContentType
	}
	o, err := s.storePut(ctx, st, p, ct, req.Body)
	if err != nil {
		return nil, err
	}
	return apigen.PutBlob201JSONResponse(s.objectView(st.ID, o)), nil
}

// storeDelete removes an object, or a folder and everything in it.
func (s *Server) storeDelete(ctx context.Context, st db.BlobStore, pathname string) (int, error) {
	gone, err := s.Store.DeleteBlobObjects(ctx, db.DeleteBlobObjectsParams{StoreID: st.ID, Pathname: pathname})
	if err != nil {
		return 0, err
	}
	for _, p := range gone {
		if s.Blob != nil {
			if err := s.Blob.Delete(ctx, blobObjectKey(st.ID, p)); err != nil {
				s.Log.WarnContext(ctx, "delete a blob's bytes", "store_id", st.ID, "err", err)
			}
		}
	}
	if len(gone) > 0 {
		s.countBlob(ctx, st, 0, 1, 0, 0)
	}
	return len(gone), nil
}

func (s *Server) DeleteBlob(ctx context.Context, req apigen.DeleteBlobRequestObject) (apigen.DeleteBlobResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	st, err := s.storeOf(ctx, a.Org.ID, req.StoreId)
	if err != nil {
		return nil, err
	}
	n, err := s.storeDelete(ctx, st, req.Params.Pathname)
	if err != nil {
		return nil, err
	}
	if n == 0 || req.Params.Pathname == "" {
		return nil, titled(errNotFound("blob_not_found", "There is no blob at that path."), "Blob not found")
	}
	return apigen.DeleteBlob204Response{}, nil
}

func (s *Server) CreateBlobFolder(ctx context.Context, req apigen.CreateBlobFolderRequestObject) (apigen.CreateBlobFolderResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	st, err := s.storeOf(ctx, a.Org.ID, req.StoreId)
	if err != nil {
		return nil, err
	}
	p := strings.TrimRight(strings.TrimSpace(req.Body.Path), "/")
	if !blobFolder.MatchString(p) {
		return nil, titled(errBadRequest("bad_folder", "A folder name cannot be empty or contain \\ ? # or *."), "Bad folder name")
	}
	marker := p + "/"
	o, err := s.Store.UpsertBlobObject(ctx, db.UpsertBlobObjectParams{StoreID: st.ID, Pathname: marker, Size: 0, ContentType: "application/x-directory"})
	if err != nil {
		return nil, err
	}
	return apigen.CreateBlobFolder201JSONResponse(s.objectView(st.ID, o)), nil
}

func (s *Server) GetBlobUsage(ctx context.Context, req apigen.GetBlobUsageRequestObject) (apigen.GetBlobUsageResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	to := time.Now().UTC()
	if req.Params.To != nil {
		to = time.Unix(*req.Params.To, 0).UTC()
	}
	from := to.Add(-12 * time.Hour)
	if req.Params.From != nil {
		from = time.Unix(*req.Params.From, 0).UTC()
	}
	if !to.After(from) {
		return nil, titled(errBadRequest("bad_range", "to must be after from"), "Bad range")
	}
	stores, err := s.Store.ListBlobStores(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListBlobUsage(ctx, db.ListBlobUsageParams{OrgID: a.Org.ID, Hour: from.Truncate(time.Hour), Hour_2: to})
	if err != nil {
		return nil, err
	}
	var conns []db.ListOrgBlobConnectionsRow
	if req.Params.Project != nil && *req.Params.Project != "" {
		if conns, err = s.Store.ListOrgBlobConnections(ctx, a.Org.ID); err != nil {
			return nil, err
		}
	}
	const n = 24
	step := to.Sub(from) / n
	out := apigen.GetBlobUsage200JSONResponse{From: from.Unix(), To: to.Unix()}
	for i := range n {
		out.Series = append(out.Series, struct {
			Advanced    int64 `json:"advanced"`
			Simple      int64 `json:"simple"`
			T           int64 `json:"t"`
			TransferIn  int64 `json:"transfer_in"`
			TransferOut int64 `json:"transfer_out"`
		}{T: from.Add(time.Duration(i) * step).Unix()})
	}
	for _, st := range stores {
		if req.Params.Project != nil && *req.Params.Project != "" && !slices.ContainsFunc(conns, func(c db.ListOrgBlobConnectionsRow) bool {
			return c.StoreID == st.ID && c.ProjectID.String() == *req.Params.Project
		}) {
			continue
		}
		tot, err := s.Store.BlobStoreTotals(ctx, st.ID)
		if err != nil {
			return nil, err
		}
		spark := make([]int64, 12)
		var simple, advanced, tin, tout int64
		for _, u := range rows {
			if u.StoreID != st.ID {
				continue
			}
			simple, advanced, tin, tout = simple+u.Simple, advanced+u.Advanced, tin+u.TransferIn, tout+u.TransferOut
			i := min(n-1, max(0, int(u.Hour.Sub(from)/max(step, 1))))
			b := &out.Series[i]
			b.Simple, b.Advanced, b.TransferIn, b.TransferOut = b.Simple+u.Simple, b.Advanced+u.Advanced, b.TransferIn+u.TransferIn, b.TransferOut+u.TransferOut
			spark[i/2] += u.Simple + u.Advanced
		}
		out.Stores = append(out.Stores, struct {
			Advanced    int64    `json:"advanced"`
			Id          string   `json:"id"`
			Name        string   `json:"name"`
			Series      *[]int64 `json:"series,omitempty"`
			Simple      int64    `json:"simple"`
			Size        int64    `json:"size"`
			TransferIn  int64    `json:"transfer_in"`
			TransferOut int64    `json:"transfer_out"`
		}{Advanced: advanced, Id: st.ID.String(), Name: st.Name, Series: &spark, Simple: simple, Size: tot.Size, TransferIn: tin, TransferOut: tout})
	}
	return out, nil
}
