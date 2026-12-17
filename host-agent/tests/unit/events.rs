use transform_agent::{
    events::{Classifier, Limiter, Raw, MIN_GAP},
    pb::{container_event::Kind, ContainerEvent},
};

fn ev(id: &str, action: &str, at_secs: i64) -> Raw {
    Raw { id: id.into(), name: format!("s-{id}"), app: format!("s-{id}"), action: action.into(), at_nanos: at_secs * 1_000_000_000, ..Default::default() }
}

fn die(id: &str, code: i64, at: i64) -> Raw {
    Raw { exit_code: Some(code), ..ev(id, "die", at) }
}

fn kill(id: &str, signal: &str, at: i64) -> Raw {
    Raw { signal: Some(signal.into()), ..ev(id, "kill", at) }
}

fn kinds(c: &mut Classifier, events: &[Raw]) -> Vec<Kind> {
    events.iter().filter_map(|e| c.observe(e)).map(|e| Kind::try_from(e.kind).unwrap()).collect()
}

#[test]
fn a_process_that_exits_on_its_own_is_a_crash_with_its_exit_code() {
    let mut c = Classifier::default();
    let out = c.observe(&die("a", 3, 1)).expect("a crash");
    assert_eq!(out.kind, Kind::Crashed as i32);
    assert_eq!(out.exit_code, 3);
    assert_eq!(out.app, "s-a");
    assert_eq!(out.container_id, "a");
}

#[test]
fn a_missing_exit_code_is_minus_one_not_zero() {
    let mut c = Classifier::default();
    let out = c.observe(&ev("a", "die", 1)).unwrap();
    assert_eq!(out.exit_code, -1);
}

#[test]
fn a_stop_we_asked_for_is_not_a_crash() {
    let mut c = Classifier::default();
    // `docker stop`: SIGTERM, then the exit, then the stop itself.
    assert!(kinds(&mut c, &[kill("a", "15", 1), die("a", 143, 2), ev("a", "stop", 2)]).is_empty());
    // A stop that had to escalate to SIGKILL.
    assert!(kinds(&mut c, &[kill("b", "15", 1), kill("b", "9", 11), die("b", 137, 11)]).is_empty());
    // Removing a running container.
    assert!(kinds(&mut c, &[kill("c", "9", 1), die("c", 137, 1), ev("c", "destroy", 1)]).is_empty());
}

#[test]
fn a_stop_does_not_hide_the_next_crash_of_a_new_container() {
    let mut c = Classifier::default();
    assert!(kinds(&mut c, &[kill("a", "15", 1), die("a", 143, 1), ev("a", "destroy", 2)]).is_empty());
    assert_eq!(kinds(&mut c, &[die("b", 1, 9)]), [Kind::Crashed]);
    // The same container crashing after a stop and a start is still caught.
    assert!(kinds(&mut c, &[kill("d", "15", 1), die("d", 143, 1), ev("d", "start", 2)]).is_empty());
    assert_eq!(kinds(&mut c, &[die("d", 2, 30)]), [Kind::Crashed]);
}

#[test]
fn a_reload_signal_is_not_a_stop() {
    let mut c = Classifier::default();
    assert_eq!(kinds(&mut c, &[kill("a", "1", 1), die("a", 1, 2)]), [Kind::Crashed]);
}

#[test]
fn running_out_of_memory_is_reported_once_as_oom_not_also_as_a_crash() {
    let mut c = Classifier::default();
    assert_eq!(kinds(&mut c, &[ev("a", "oom", 1), die("a", 137, 1)]), [Kind::Oom]);
    // The next ordinary crash of the same container is a crash again.
    assert_eq!(kinds(&mut c, &[die("a", 1, 60)]), [Kind::Crashed]);
}

#[test]
fn a_restart_after_a_crash_is_reported_once_whichever_event_announces_it() {
    let mut c = Classifier::default();
    assert_eq!(kinds(&mut c, &[die("a", 1, 1), ev("a", "start", 3)]), [Kind::Crashed, Kind::Restarted]);
    assert_eq!(kinds(&mut c, &[die("b", 1, 1), ev("b", "restart", 3), ev("b", "start", 3)]), [Kind::Crashed, Kind::Restarted]);
}

#[test]
fn a_first_start_is_not_a_restart() {
    let mut c = Classifier::default();
    assert!(kinds(&mut c, &[ev("a", "start", 1)]).is_empty());
}

#[test]
fn an_operator_stop_after_a_crash_cancels_the_pending_restart() {
    let mut c = Classifier::default();
    assert_eq!(kinds(&mut c, &[die("a", 1, 1), ev("a", "stop", 2), ev("a", "start", 90)]), [Kind::Crashed]);
}

#[test]
fn a_failing_health_check_is_reported_and_a_recovery_is_not() {
    let mut c = Classifier::default();
    assert_eq!(kinds(&mut c, &[ev("a", "health_status: unhealthy", 1)]), [Kind::Unhealthy]);
    assert!(kinds(&mut c, &[ev("a", "health_status: healthy", 9)]).is_empty());
}

#[test]
fn the_container_held_aside_during_a_deploy_and_strangers_are_ignored() {
    let mut c = Classifier::default();
    let prev = Raw { name: "s-a-PREV".into(), ..die("a", 1, 1) };
    assert!(c.observe(&prev).is_none());
    let stranger = Raw { app: String::new(), ..die("x", 1, 1) };
    assert!(c.observe(&stranger).is_none(), "no app label: not ours");
    assert!(c.observe(&Raw { id: String::new(), ..die("y", 1, 1) }).is_none());
}

fn crash(app: &str, at_secs: i64) -> ContainerEvent {
    ContainerEvent { app: app.into(), kind: Kind::Crashed as i32, ts_unix_nanos: at_secs * 1_000_000_000, ..Default::default() }
}

#[test]
fn a_crash_loop_is_cut_to_one_report_per_window_and_the_next_counts_what_was_left_out() {
    let mut l = Limiter::default();
    let gap = MIN_GAP.as_secs() as i64;
    assert_eq!(l.admit(crash("a", 100)).map(|e| e.suppressed), Some(0));
    assert!(l.admit(crash("a", 101)).is_none());
    assert!(l.admit(crash("a", 102)).is_none());
    assert_eq!(l.admit(crash("a", 100 + gap)).map(|e| e.suppressed), Some(2));
    assert_eq!(l.admit(crash("a", 100 + 2 * gap)).map(|e| e.suppressed), Some(0), "the count starts over");
}

#[test]
fn the_window_is_per_app_and_per_kind() {
    let mut l = Limiter::default();
    assert!(l.admit(crash("a", 100)).is_some());
    assert!(l.admit(crash("b", 100)).is_some(), "another app");
    let oom = ContainerEvent { kind: Kind::Oom as i32, ..crash("a", 100) };
    assert!(l.admit(oom).is_some(), "another kind");
}
