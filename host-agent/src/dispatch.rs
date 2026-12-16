use crate::{
    error::AgentError,
    pb::{agent_message::Payload as Out, control_message::Payload as In, *},
    Agent,
};
use std::{
    collections::HashMap,
    sync::{Arc, Mutex},
};
use tokio::sync::mpsc;
use tokio_util::sync::CancellationToken;

pub type Outbound = mpsc::Sender<AgentMessage>;

/// Routes commands from one control-plane session. Dropping the session token
/// cancels every command still running for it.
#[derive(Clone)]
pub struct Dispatcher {
    agent: Arc<Agent>,
    tx: Outbound,
    session: CancellationToken,
    inflight: Arc<Mutex<HashMap<String, CancellationToken>>>,
}

pub fn message(request_id: &str, payload: Out) -> AgentMessage {
    AgentMessage { request_id: request_id.to_string(), payload: Some(payload) }
}

fn error_message(request_id: &str, e: &AgentError) -> AgentMessage {
    message(
        request_id,
        Out::Error(CommandError { code: e.code() as i32, message: e.to_string(), detail: e.detail() }),
    )
}

impl Dispatcher {
    pub fn new(agent: Arc<Agent>, tx: Outbound, session: CancellationToken) -> Self {
        Self { agent, tx, session, inflight: Arc::default() }
    }

    pub fn inflight(&self) -> u32 {
        self.inflight.lock().unwrap().len() as u32
    }

    pub fn handle(&self, msg: ControlMessage) {
        let ControlMessage { request_id, payload } = msg;
        let Some(payload) = payload else {
            self.reply_err(&request_id, AgentError::InvalidArgument("empty payload".into()));
            return;
        };
        match payload {
            In::Ack(_) => {}
            In::Cancel(c) => {
                let token = self.inflight.lock().unwrap().get(&c.target_request_id).cloned();
                match token {
                    Some(t) => {
                        t.cancel();
                        self.reply(message(
                            &request_id,
                            Out::Result(CommandResult { summary: "cancel requested".into(), detail: None }),
                        ));
                    }
                    None => self.reply_err(
                        &request_id,
                        AgentError::NotFound(format!("request {}", c.target_request_id)),
                    ),
                }
            }
            command => self.start(request_id, command),
        }
    }

    fn start(&self, request_id: String, command: In) {
        if request_id.is_empty() {
            self.reply_err(&request_id, AgentError::InvalidArgument("request_id is required".into()));
            return;
        }
        let token = self.session.child_token();
        {
            let mut inflight = self.inflight.lock().unwrap();
            if inflight.contains_key(&request_id) {
                drop(inflight);
                self.reply_err(&request_id, AgentError::AlreadyExists(format!("request {request_id}")));
                return;
            }
            inflight.insert(request_id.clone(), token.clone());
        }
        let this = self.clone();
        tokio::spawn(async move {
            this.reply(message(&request_id, Out::Accepted(CommandAccepted {})));
            let ctx = Ctx { agent: this.agent.clone(), request_id: request_id.clone(), tx: this.tx.clone(), cancel: token };
            let outcome = execute(ctx, command).await;
            this.inflight.lock().unwrap().remove(&request_id);
            match outcome {
                Ok(result) => this.reply(message(&request_id, Out::Result(result))),
                Err(e) => this.reply_err(&request_id, e),
            }
        });
    }

    /// Final replies must not be lost, so they wait for channel space off the
    /// caller's thread.
    fn reply(&self, msg: AgentMessage) {
        let tx = self.tx.clone();
        tokio::spawn(async move {
            let _ = tx.send(msg).await;
        });
    }

    fn reply_err(&self, request_id: &str, e: AgentError) {
        self.reply(error_message(request_id, &e));
    }
}

/// What a command handler gets to work with.
pub struct Ctx {
    pub agent: Arc<Agent>,
    pub request_id: String,
    pub tx: Outbound,
    pub cancel: CancellationToken,
}

impl Ctx {
    pub async fn progress(&self, phase: &str, detail: &str) {
        let _ = self
            .tx
            .send(message(&self.request_id, Out::Progress(Progress { phase: phase.into(), detail: detail.into() })))
            .await;
    }
}

/// Later phases replace each arm with a real handler in its own module.
async fn execute(_ctx: Ctx, command: In) -> Result<CommandResult, AgentError> {
    match command {
        In::DeployContainer(_) => Err(AgentError::Unimplemented("deploy_container")),
        In::StopContainer(_) => Err(AgentError::Unimplemented("stop_container")),
        In::ContainerStatus(_) => Err(AgentError::Unimplemented("container_status")),
        In::StreamLogs(_) => Err(AgentError::Unimplemented("stream_logs")),
        In::DeployStaticSite(_) => Err(AgentError::Unimplemented("deploy_static_site")),
        In::Cancel(_) | In::Ack(_) => unreachable!("handled in Dispatcher::handle"),
    }
}
