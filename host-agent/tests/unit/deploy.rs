use base64::Engine as _;
use std::{collections::HashMap, time::Duration};
use transform_agent::{
    deploy::*,
    pb::{health_check, HealthCheck, HttpCheck, PortMapping},
};


#[test]
fn app_names() {
    for ok in ["web", "a", "my-app_2.0", "0day"] {
        assert!(validate_app(ok).is_ok(), "{ok}");
    }
    for bad in ["", "-x", ".x", "Web", "a b", "a/b", "a:b", &"x".repeat(64)] {
        assert!(validate_app(bad).is_err(), "{bad}");
    }
}

#[test]
fn container_names_are_prefixed() {
    assert_eq!(container_name("web"), "transform-web");
}

#[test]
fn ports_reject_zero_and_overflow() {
    let pm = |h, c| PortMapping { host_port: h, container_port: c, host_ip: String::new() };
    assert_eq!(parse_ports(&[pm(8080, 80)]).unwrap(), vec![(8080, 80)]);
    assert!(parse_ports(&[pm(0, 80)]).is_err());
    assert!(parse_ports(&[pm(8080, 70000)]).is_err());
}

fn http(port: u32, path: &str, status: u32, timeout: u32) -> HealthCheck {
    HealthCheck {
        check: Some(health_check::Check::Http(HttpCheck { port, path: path.into(), expect_status: status })),
        timeout_secs: timeout,
        interval_secs: 0,
    }
}

#[test]
fn health_plan_defaults() {
    let p = HealthPlan::from_request(None, &[]).unwrap();
    assert_eq!(p.probe, Probe::Settle);
    assert_eq!(p.timeout, SETTLE);

    let p = HealthPlan::from_request(Some(&http(0, "", 0, 0)), &[(8080, 80)]).unwrap();
    assert_eq!(p.probe, Probe::Http { port: 8080, path: "/".into(), expect_status: 0 });
    assert_eq!(p.timeout, Duration::from_secs(60));
    assert_eq!(p.interval, Duration::from_secs(2));

    let p = HealthPlan::from_request(Some(&http(9000, "/up", 204, 10)), &[(8080, 80)]).unwrap();
    assert_eq!(p.probe, Probe::Http { port: 9000, path: "/up".into(), expect_status: 204 });
    assert_eq!(p.timeout, Duration::from_secs(10));
}

#[test]
fn health_plan_rejects_bad_input() {
    assert!(HealthPlan::from_request(Some(&http(0, "/", 0, 0)), &[]).is_err(), "no port to default to");
    assert!(HealthPlan::from_request(Some(&http(80, "up", 0, 0)), &[]).is_err(), "path without slash");
    assert!(HealthPlan::from_request(Some(&http(80, "/", 99, 0)), &[]).is_err());
    assert!(HealthPlan::from_request(Some(&http(80, "/", 700, 0)), &[]).is_err());
    assert!(HealthPlan::from_request(Some(&http(70000, "/", 0, 0)), &[]).is_err());
}

#[test]
fn status_matching() {
    assert!(status_matches(0, 200) && status_matches(0, 299));
    assert!(!status_matches(0, 301) && !status_matches(0, 404) && !status_matches(0, 500));
    assert!(status_matches(404, 404) && !status_matches(404, 200));
}

#[test]
fn prev_name_cannot_collide_with_an_app_container() {
    let prev = prev_name(&container_name("web"));
    assert_eq!(prev, "transform-web-PREV");
    // Apps are lowercase-only, so no app container can be named like this.
    assert!(validate_app("web-PREV").is_err());
}

#[test]
fn secrets_are_masked_in_failure_logs() {
    let env = HashMap::from([("TOKEN".to_string(), "hunter2hunter2".to_string()), ("PORT".to_string(), "80".to_string())]);
    let keys = vec!["TOKEN".to_string(), "PORT".to_string()];
    let out = mask_secrets("boot hunter2hunter2 on 80 ok hunter2hunter2", &env, &keys);
    assert_eq!(out, "boot **** on 80 ok ****", "short values are left alone to avoid shredding logs");
}

#[test]
fn registry_auth_parsing() {
    assert!(parse_registry_auth("").unwrap().is_none());
    let b64 = base64::engine::general_purpose::STANDARD
        .encode(r#"{"username":"u","password":"p","serveraddress":"r.example.com"}"#);
    let c = parse_registry_auth(&b64).unwrap().unwrap();
    assert_eq!(c.username.as_deref(), Some("u"));
    assert!(parse_registry_auth("%%%").is_err());
    assert!(parse_registry_auth(&base64::engine::general_purpose::STANDARD.encode("nope")).is_err());
}

#[test]
fn health_checks_reach_the_container_where_it_is_published() {
    let plan = HealthPlan::from_request(Some(&http(0, "/", 0, 0)), &[(8080, 80)]).unwrap();
    assert_eq!(plan.host, "127.0.0.1");
    assert_eq!(plan.reaching("10.1.2.3".into()).host, "10.1.2.3");
    assert_eq!(HealthPlan::from_request(None, &[]).unwrap().host, "127.0.0.1");
}
