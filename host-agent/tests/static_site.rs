//! End to end: fake control plane -> agent -> local artifact server -> S3 mock.
//! Opt in with:  S3_TESTS=1 cargo test --test static_site -- --ignored
//! Starts (and removes) an adobe/s3mock container named transform-agent-it-s3-<pid>.
//! (Docker Hub no longer serves minio/minio and Quay refuses anonymous pulls,
//! so a real S3-compatible mock stands in; the agent code path is identical.)

mod support;

use aws_sdk_s3::Client;
use sha2::{Digest, Sha256};
use std::{collections::HashMap, sync::Arc, time::Duration};
use support::{test_config, FakeCp};
use tokio::{
    io::{AsyncReadExt, AsyncWriteExt},
    net::TcpListener,
};
use tokio_util::sync::CancellationToken;
use transform_agent::{
    conn,
    pb::{agent_message::Payload as Out, command_result::Detail, control_message::Payload as In, *},
    Agent,
};

const BUCKET: &str = "sites";
const USER: &str = "minioadmin";

struct S3Guard(String);
impl Drop for S3Guard {
    fn drop(&mut self) {
        let _ = std::process::Command::new("docker").args(["rm", "-f", &self.0]).output();
    }
}

fn free_port() -> u16 {
    std::net::TcpListener::bind("127.0.0.1:0").unwrap().local_addr().unwrap().port()
}

async fn start_s3() -> (S3Guard, String) {
    let name = format!("transform-agent-it-s3-{}", std::process::id());
    let port = free_port();
    let guard = S3Guard(name.clone());
    let out = std::process::Command::new("docker")
        .args(["run", "-d", "--rm", "--name", &name, "-p", &format!("127.0.0.1:{port}:9090")])
        .args(["-e", &format!("COM_ADOBE_TESTING_S3MOCK_STORE_INITIAL_BUCKETS={BUCKET}")])
        .arg("adobe/s3mock")
        .output()
        .unwrap();
    assert!(out.status.success(), "docker run s3mock: {}", String::from_utf8_lossy(&out.stderr));
    let endpoint = format!("http://127.0.0.1:{port}");
    let http = reqwest::Client::new();
    for _ in 0..60 {
        if http.get(format!("{endpoint}/")).send().await.is_ok_and(|r| r.status().is_success()) {
            return (guard, endpoint);
        }
        tokio::time::sleep(Duration::from_millis(500)).await;
    }
    panic!("s3 mock did not become ready");
}

async fn s3(endpoint: &str) -> Client {
    // Same standard credential chain the agent uses.
    std::env::set_var("AWS_ACCESS_KEY_ID", USER);
    std::env::set_var("AWS_SECRET_ACCESS_KEY", USER);
    let sdk = aws_config::defaults(aws_config::BehaviorVersion::latest())
        .region(aws_config::Region::new("us-east-1"))
        .load()
        .await;
    Client::from_conf(aws_sdk_s3::config::Builder::from(&sdk).endpoint_url(endpoint).force_path_style(true).build())
}

fn tar_gz(files: &[(&str, &str)]) -> Vec<u8> {
    let mut raw = Vec::new();
    {
        let gz = flate2::write::GzEncoder::new(&mut raw, flate2::Compression::fast());
        let mut b = tar::Builder::new(gz);
        for (path, body) in files {
            let mut h = tar::Header::new_gnu();
            h.set_size(body.len() as u64);
            h.set_mode(0o644);
            h.set_cksum();
            b.append_data(&mut h, path, body.as_bytes()).unwrap();
        }
        b.into_inner().unwrap().finish().unwrap();
    }
    raw
}

/// Serves fixed bodies by request path; enough HTTP for reqwest.
async fn artifact_server(routes: HashMap<String, Vec<u8>>) -> String {
    let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
    let addr = listener.local_addr().unwrap();
    let routes = Arc::new(routes);
    tokio::spawn(async move {
        loop {
            let Ok((mut sock, _)) = listener.accept().await else { return };
            let routes = routes.clone();
            tokio::spawn(async move {
                let mut buf = vec![0u8; 4096];
                let n = sock.read(&mut buf).await.unwrap_or(0);
                let req = String::from_utf8_lossy(&buf[..n]).to_string();
                let path = req.split_whitespace().nth(1).unwrap_or("/").to_string();
                let (status, body) = match routes.get(&path) {
                    Some(b) => ("200 OK", b.as_slice()),
                    None => ("404 Not Found", &b""[..]),
                };
                let head = format!("HTTP/1.1 {status}\r\nContent-Length: {}\r\nConnection: close\r\n\r\n", body.len());
                let _ = sock.write_all(head.as_bytes()).await;
                let _ = sock.write_all(body).await;
            });
        }
    });
    format!("http://{addr}")
}

/// Some S3 implementations normalize "a; b" to "a;b" in Content-Type.
fn squash(s: &str) -> String {
    s.replace("; ", ";")
}

fn sha(bytes: &[u8]) -> String {
    hex::encode(Sha256::digest(bytes))
}

fn deploy(base: &str, path: &str, bytes: &[u8], endpoint: &str) -> In {
    In::DeployStaticSite(DeployStaticSite {
        site: "blog".into(),
        artifact_url: format!("{base}{path}"),
        sha256: sha(bytes),
        target: Some(S3Target { bucket: BUCKET.into(), prefix: "sites/blog".into(), region: "us-east-1".into(), endpoint: endpoint.into() }),
    })
}

async fn send_and_wait(cp: &mut FakeCp, id: &str, p: In) -> AgentMessage {
    cp.send(ControlMessage { request_id: id.into(), payload: Some(p) }).await;
    cp.recv_where(120, |o| matches!(o, Out::Result(_) | Out::Error(_))).await
}

fn stats(m: &AgentMessage) -> StaticSiteResult {
    match &m.payload {
        Some(Out::Result(CommandResult { detail: Some(Detail::StaticSite(s)), .. })) => *s,
        other => panic!("expected static site result, got {other:?}"),
    }
}

async fn object(c: &Client, key: &str) -> Option<(Vec<u8>, String, String)> {
    let out = c.get_object().bucket(BUCKET).key(key).send().await.ok()?;
    let ct = out.content_type().unwrap_or_default().to_string();
    let cc = out.cache_control().unwrap_or_default().to_string();
    Some((out.body.collect().await.unwrap().to_vec(), ct, cc))
}

#[tokio::test]
#[ignore = "needs Docker and network; set S3_TESTS=1"]
async fn static_site_deploys_to_s3() {
    if !std::env::var("S3_TESTS").is_ok_and(|v| v == "1") {
        eprintln!("skipped: S3_TESTS != 1");
        return;
    }
    let (_s3_container, endpoint) = start_s3().await;
    let client = s3(&endpoint).await; // the bucket is created by the container's initial-buckets setting

    let v1 = tar_gz(&[("index.html", "<h1>v1</h1>"), ("assets/app.3f2a9c1b.js", "console.log(1)"), ("old.txt", "going away"), ("same.css", "body{}")]);
    let v2 = tar_gz(&[("index.html", "<h1>v2</h1>"), ("assets/app.9d8c7b6a.js", "console.log(2)"), ("same.css", "body{}")]);
    let base = artifact_server(HashMap::from([("/v1.tgz".into(), v1.clone()), ("/v2.tgz".into(), v2.clone())])).await;

    let mut cp = FakeCp::start(None).await;
    let cfg = test_config(cp.addr);
    let state_dir = cfg.state_dir.clone();
    let shutdown = CancellationToken::new();
    tokio::spawn(conn::run(Agent::new(cfg).unwrap(), shutdown.clone()));
    cp.recv_where(10, |p| matches!(p, Out::Hello(_))).await;

    // First deploy: everything is new.
    let r1 = send_and_wait(&mut cp, "s1", deploy(&base, "/v1.tgz", &v1, &endpoint)).await;
    assert_eq!(stats(&r1), StaticSiteResult { uploaded: 4, deleted: 0, unchanged: 0 });
    let (body, ct, cc) = object(&client, "sites/blog/index.html").await.expect("index.html uploaded");
    assert_eq!((body.as_slice(), squash(&ct).as_str(), cc.as_str()), (&b"<h1>v1</h1>"[..], "text/html;charset=utf-8", "no-cache"));
    let (_, ct, cc) = object(&client, "sites/blog/assets/app.3f2a9c1b.js").await.unwrap();
    assert_eq!((squash(&ct).as_str(), cc.as_str()), ("text/javascript;charset=utf-8", "public, max-age=31536000, immutable"));
    assert!(object(&client, "sites/blog/.transform-manifest.json").await.is_some());

    // Redeploy: one changed, one new, one unchanged, two removed.
    let r2 = send_and_wait(&mut cp, "s2", deploy(&base, "/v2.tgz", &v2, &endpoint)).await;
    assert_eq!(stats(&r2), StaticSiteResult { uploaded: 2, deleted: 2, unchanged: 1 });
    assert_eq!(object(&client, "sites/blog/index.html").await.unwrap().0, b"<h1>v2</h1>");
    assert!(object(&client, "sites/blog/old.txt").await.is_none(), "removed file must be deleted");
    assert!(object(&client, "sites/blog/assets/app.3f2a9c1b.js").await.is_none(), "old hashed asset must be deleted");
    assert!(object(&client, "sites/blog/assets/app.9d8c7b6a.js").await.is_some());

    // A wrong checksum is rejected before anything changes.
    let manifest_before = object(&client, "sites/blog/.transform-manifest.json").await.unwrap().0;
    let mut bad = deploy(&base, "/v1.tgz", &v1, &endpoint);
    if let In::DeployStaticSite(d) = &mut bad {
        d.sha256 = sha(b"something else");
    }
    let r3 = send_and_wait(&mut cp, "s3", bad).await;
    let Some(Out::Error(e)) = r3.payload else { panic!("expected error: {r3:?}") };
    assert_eq!(ErrorCode::try_from(e.code).unwrap(), ErrorCode::InvalidArgument);
    assert!(e.message.contains("sha256 mismatch"), "{}", e.message);
    assert_eq!(object(&client, "sites/blog/.transform-manifest.json").await.unwrap().0, manifest_before);
    assert_eq!(object(&client, "sites/blog/index.html").await.unwrap().0, b"<h1>v2</h1>");

    // A missing artifact is reported, not swallowed.
    let r4 = send_and_wait(&mut cp, "s4", deploy(&base, "/missing.tgz", b"x", &endpoint)).await;
    let Some(Out::Error(e)) = r4.payload else { panic!("expected error: {r4:?}") };
    assert!(e.message.contains("404"), "{}", e.message);

    // A no-op redeploy still reports each phase.
    cp.send(ControlMessage { request_id: "s5".into(), payload: Some(deploy(&base, "/v2.tgz", &v2, &endpoint)) }).await;
    for phase in ["downloading", "extracting", "hashing", "diffing"] {
        cp.recv_where(60, |p| matches!(p, Out::Progress(pr) if pr.phase == phase)).await;
    }
    let done = cp.recv_where(60, |o| matches!(o, Out::Result(_) | Out::Error(_))).await;
    assert_eq!(stats(&done), StaticSiteResult { uploaded: 0, deleted: 0, unchanged: 3 });

    shutdown.cancel();
    std::fs::remove_dir_all(state_dir).ok();
}
