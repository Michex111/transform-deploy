//! In-memory `Store` that records what happened, for sync tests.
use std::{collections::BTreeMap, path::Path, sync::Mutex};
use transform_agent::{
    error::AgentError,
    static_site::store::{ObjectMeta, Store},
};

/// body, content-type, cache-control
type Object = (Vec<u8>, String, String);

#[derive(Default)]
pub struct MemStore {
    pub objects: Mutex<BTreeMap<String, Object>>,
    pub log: Mutex<Vec<String>>,                                      // "put:<key>" / "delete:<key>"
    pub fail_put: Mutex<Option<String>>,                              // fail uploads of this key
}

impl MemStore {
    pub fn body(&self, key: &str) -> Option<Vec<u8>> {
        self.objects.lock().unwrap().get(key).map(|o| o.0.clone())
    }
    pub fn meta(&self, key: &str) -> Option<(String, String)> {
        self.objects.lock().unwrap().get(key).map(|o| (o.1.clone(), o.2.clone()))
    }
    pub fn keys(&self) -> Vec<String> {
        self.objects.lock().unwrap().keys().cloned().collect()
    }
    pub fn seed(&self, key: &str, body: &[u8]) {
        self.objects.lock().unwrap().insert(key.into(), (body.to_vec(), String::new(), String::new()));
    }
    pub fn take_log(&self) -> Vec<String> {
        std::mem::take(&mut *self.log.lock().unwrap())
    }
}

impl Store for MemStore {
    async fn get(&self, key: &str) -> Result<Option<Vec<u8>>, AgentError> {
        Ok(self.body(key))
    }
    async fn put_file(&self, key: &str, path: &Path, meta: &ObjectMeta) -> Result<(), AgentError> {
        let body = std::fs::read(path).map_err(|e| AgentError::Internal(e.to_string()))?;
        self.put_bytes(key, body, meta).await
    }
    async fn put_bytes(&self, key: &str, body: Vec<u8>, meta: &ObjectMeta) -> Result<(), AgentError> {
        if self.fail_put.lock().unwrap().as_deref() == Some(key) {
            return Err(AgentError::Internal(format!("injected failure for {key}")));
        }
        self.log.lock().unwrap().push(format!("put:{key}"));
        self.objects.lock().unwrap().insert(key.into(), (body, meta.content_type.clone(), meta.cache_control.clone()));
        Ok(())
    }
    async fn delete_many(&self, keys: &[String]) -> Result<(), AgentError> {
        for k in keys {
            self.log.lock().unwrap().push(format!("delete:{k}"));
            self.objects.lock().unwrap().remove(k);
        }
        Ok(())
    }
}
