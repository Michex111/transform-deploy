package api

// Operations of the `storage` area that the dashboard calls and this server does not serve yet.
// Each answers 501 until its phase of control-plane/PLAN.md (Round 5) replaces it with a handler file.

import (
	"context"

	"transform-deploy/control-plane/internal/api/apigen"
)

func (s *Server) ListBlobRegions(ctx context.Context, request apigen.ListBlobRegionsRequestObject) (apigen.ListBlobRegionsResponseObject, error) {
	return nil, errNotImplemented("listBlobRegions")
}

func (s *Server) GetBlobUsage(ctx context.Context, request apigen.GetBlobUsageRequestObject) (apigen.GetBlobUsageResponseObject, error) {
	return nil, errNotImplemented("getBlobUsage")
}

func (s *Server) ListBlobStores(ctx context.Context, request apigen.ListBlobStoresRequestObject) (apigen.ListBlobStoresResponseObject, error) {
	return nil, errNotImplemented("listBlobStores")
}

func (s *Server) CreateBlobStore(ctx context.Context, request apigen.CreateBlobStoreRequestObject) (apigen.CreateBlobStoreResponseObject, error) {
	return nil, errNotImplemented("createBlobStore")
}

func (s *Server) DeleteBlobStore(ctx context.Context, request apigen.DeleteBlobStoreRequestObject) (apigen.DeleteBlobStoreResponseObject, error) {
	return nil, errNotImplemented("deleteBlobStore")
}

func (s *Server) GetBlobStore(ctx context.Context, request apigen.GetBlobStoreRequestObject) (apigen.GetBlobStoreResponseObject, error) {
	return nil, errNotImplemented("getBlobStore")
}

func (s *Server) UpdateBlobStore(ctx context.Context, request apigen.UpdateBlobStoreRequestObject) (apigen.UpdateBlobStoreResponseObject, error) {
	return nil, errNotImplemented("updateBlobStore")
}

func (s *Server) CreateBlobAccessKey(ctx context.Context, request apigen.CreateBlobAccessKeyRequestObject) (apigen.CreateBlobAccessKeyResponseObject, error) {
	return nil, errNotImplemented("createBlobAccessKey")
}

func (s *Server) RevokeBlobAccessKey(ctx context.Context, request apigen.RevokeBlobAccessKeyRequestObject) (apigen.RevokeBlobAccessKeyResponseObject, error) {
	return nil, errNotImplemented("revokeBlobAccessKey")
}

func (s *Server) DeleteBlob(ctx context.Context, request apigen.DeleteBlobRequestObject) (apigen.DeleteBlobResponseObject, error) {
	return nil, errNotImplemented("deleteBlob")
}

func (s *Server) ListBlobs(ctx context.Context, request apigen.ListBlobsRequestObject) (apigen.ListBlobsResponseObject, error) {
	return nil, errNotImplemented("listBlobs")
}

func (s *Server) PutBlob(ctx context.Context, request apigen.PutBlobRequestObject) (apigen.PutBlobResponseObject, error) {
	return nil, errNotImplemented("putBlob")
}

func (s *Server) ConnectBlobStore(ctx context.Context, request apigen.ConnectBlobStoreRequestObject) (apigen.ConnectBlobStoreResponseObject, error) {
	return nil, errNotImplemented("connectBlobStore")
}

func (s *Server) DisconnectBlobStore(ctx context.Context, request apigen.DisconnectBlobStoreRequestObject) (apigen.DisconnectBlobStoreResponseObject, error) {
	return nil, errNotImplemented("disconnectBlobStore")
}

func (s *Server) RenameBlobConnection(ctx context.Context, request apigen.RenameBlobConnectionRequestObject) (apigen.RenameBlobConnectionResponseObject, error) {
	return nil, errNotImplemented("renameBlobConnection")
}

func (s *Server) ListBlobCredentials(ctx context.Context, request apigen.ListBlobCredentialsRequestObject) (apigen.ListBlobCredentialsResponseObject, error) {
	return nil, errNotImplemented("listBlobCredentials")
}

func (s *Server) IssueBlobEnvLocal(ctx context.Context, request apigen.IssueBlobEnvLocalRequestObject) (apigen.IssueBlobEnvLocalResponseObject, error) {
	return nil, errNotImplemented("issueBlobEnvLocal")
}

func (s *Server) CreateBlobFolder(ctx context.Context, request apigen.CreateBlobFolderRequestObject) (apigen.CreateBlobFolderResponseObject, error) {
	return nil, errNotImplemented("createBlobFolder")
}

func (s *Server) RotateBlobCredentials(ctx context.Context, request apigen.RotateBlobCredentialsRequestObject) (apigen.RotateBlobCredentialsResponseObject, error) {
	return nil, errNotImplemented("rotateBlobCredentials")
}

func (s *Server) CreateBlobToken(ctx context.Context, request apigen.CreateBlobTokenRequestObject) (apigen.CreateBlobTokenResponseObject, error) {
	return nil, errNotImplemented("createBlobToken")
}

func (s *Server) RevokeBlobToken(ctx context.Context, request apigen.RevokeBlobTokenRequestObject) (apigen.RevokeBlobTokenResponseObject, error) {
	return nil, errNotImplemented("revokeBlobToken")
}
