//! Where a site lives. `Store` is the seam that lets the sync logic be tested
//! without S3; `S3Store` is the real implementation (S3, MinIO, R2).

use crate::{error::AgentError, pb::S3Target};
use aws_config::{BehaviorVersion, Region};
use aws_sdk_s3::{
    error::DisplayErrorContext,
    primitives::ByteStream,
    types::{Delete, ObjectIdentifier},
    Client,
};
use std::{future::Future, path::Path};

pub struct ObjectMeta {
    pub content_type: String,
    pub cache_control: String,
}

/// Keys are site-relative; the store adds its own prefix.
pub trait Store: Send + Sync {
    fn get(&self, key: &str) -> impl Future<Output = Result<Option<Vec<u8>>, AgentError>> + Send;
    fn put_file(&self, key: &str, path: &Path, meta: &ObjectMeta) -> impl Future<Output = Result<(), AgentError>> + Send;
    fn put_bytes(&self, key: &str, body: Vec<u8>, meta: &ObjectMeta) -> impl Future<Output = Result<(), AgentError>> + Send;
    fn delete_many(&self, keys: &[String]) -> impl Future<Output = Result<(), AgentError>> + Send;
}

pub struct S3Store {
    client: Client,
    bucket: String,
    prefix: String, // no leading or trailing '/'
}

fn internal(e: impl std::fmt::Display) -> AgentError {
    AgentError::Internal(e.to_string())
}

fn s3_err(what: &str, e: &(impl std::error::Error + 'static)) -> AgentError {
    AgentError::Internal(format!("s3 {what}: {}", DisplayErrorContext(e)))
}

impl S3Store {
    /// Credentials come from the standard AWS chain (env vars, profile, instance role).
    pub async fn connect(t: &S3Target) -> Self {
        let mut loader = aws_config::defaults(BehaviorVersion::latest());
        if !t.region.is_empty() {
            loader = loader.region(Region::new(t.region.clone()));
        }
        let sdk = loader.load().await;
        let mut conf = aws_sdk_s3::config::Builder::from(&sdk);
        if !t.endpoint.is_empty() {
            // Self-hosted and R2-style endpoints want path-style addressing.
            conf = conf.endpoint_url(&t.endpoint).force_path_style(true);
        }
        Self { client: Client::from_conf(conf.build()), bucket: t.bucket.clone(), prefix: normalize_prefix(&t.prefix) }
    }

    fn key(&self, rel: &str) -> String {
        object_key(&self.prefix, rel)
    }
}

pub fn normalize_prefix(p: &str) -> String {
    p.trim_matches('/').to_string()
}

pub fn object_key(prefix: &str, rel: &str) -> String {
    if prefix.is_empty() {
        rel.to_string()
    } else {
        format!("{prefix}/{rel}")
    }
}

impl Store for S3Store {
    async fn get(&self, key: &str) -> Result<Option<Vec<u8>>, AgentError> {
        match self.client.get_object().bucket(&self.bucket).key(self.key(key)).send().await {
            Ok(out) => {
                let bytes = out.body.collect().await.map_err(|e| s3_err("read", &e))?;
                Ok(Some(bytes.to_vec()))
            }
            Err(e) if e.as_service_error().is_some_and(|se| se.is_no_such_key()) => Ok(None),
            Err(e) => Err(s3_err("get", &e)),
        }
    }

    async fn put_file(&self, key: &str, path: &Path, meta: &ObjectMeta) -> Result<(), AgentError> {
        let body = match ByteStream::from_path(path).await {
            Ok(b) => b,
            Err(e) => return Err(AgentError::Internal(format!("reading {key}: {e}"))),
        };
        self.client
            .put_object()
            .bucket(&self.bucket)
            .key(self.key(key))
            .content_type(&meta.content_type)
            .cache_control(&meta.cache_control)
            .body(body)
            .send()
            .await
            .map_err(|e| s3_err(&format!("put {key}"), &e))?;
        Ok(())
    }

    async fn put_bytes(&self, key: &str, body: Vec<u8>, meta: &ObjectMeta) -> Result<(), AgentError> {
        self.client
            .put_object()
            .bucket(&self.bucket)
            .key(self.key(key))
            .content_type(&meta.content_type)
            .cache_control(&meta.cache_control)
            .body(ByteStream::from(body))
            .send()
            .await
            .map_err(|e| s3_err(&format!("put {key}"), &e))?;
        Ok(())
    }

    async fn delete_many(&self, keys: &[String]) -> Result<(), AgentError> {
        // The API takes at most 1000 keys per request.
        for batch in keys.chunks(1000) {
            let mut ids = Vec::with_capacity(batch.len());
            for k in batch {
                ids.push(ObjectIdentifier::builder().key(self.key(k)).build().map_err(internal)?);
            }
            let delete = Delete::builder().set_objects(Some(ids)).quiet(true).build().map_err(internal)?;
            let out = self
                .client
                .delete_objects()
                .bucket(&self.bucket)
                .delete(delete)
                .send()
                .await
                .map_err(|e| s3_err("delete", &e))?;
            if let Some(first) = out.errors().first() {
                return Err(AgentError::Internal(format!(
                    "s3 delete failed for {} object(s); first: {} ({})",
                    out.errors().len(),
                    first.key().unwrap_or("?"),
                    first.message().unwrap_or("no message")
                )));
            }
        }
        Ok(())
    }
}
