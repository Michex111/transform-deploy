use crate::docker::DockerError;
use crate::pb::ErrorCode;

#[derive(Debug, thiserror::Error)]
pub enum AgentError {
    #[error("invalid argument: {0}")]
    InvalidArgument(String),
    #[error("{0} is not implemented")]
    Unimplemented(&'static str),
    #[error("not found: {0}")]
    NotFound(String),
    #[error("already exists: {0}")]
    AlreadyExists(String),
    #[error("health check failed: {message}")]
    HealthCheckFailed { message: String, detail: String },
    #[error("cancelled")]
    Cancelled,
    #[error("timed out: {0}")]
    TimedOut(String),
    #[error("internal: {0}")]
    Internal(String),
}

impl AgentError {
    pub fn code(&self) -> ErrorCode {
        match self {
            Self::InvalidArgument(_) => ErrorCode::InvalidArgument,
            Self::Unimplemented(_) => ErrorCode::Unimplemented,
            Self::NotFound(_) => ErrorCode::NotFound,
            Self::AlreadyExists(_) => ErrorCode::AlreadyExists,
            Self::HealthCheckFailed { .. } => ErrorCode::HealthCheckFailed,
            Self::Cancelled => ErrorCode::Cancelled,
            Self::TimedOut(_) => ErrorCode::TimedOut,
            Self::Internal(_) => ErrorCode::Internal,
        }
    }

    pub fn detail(&self) -> String {
        match self {
            Self::HealthCheckFailed { detail, .. } => detail.clone(),
            _ => String::new(),
        }
    }
}

impl From<DockerError> for AgentError {
    fn from(e: DockerError) -> Self {
        match e {
            DockerError::NotFound(n) => Self::NotFound(n),
            DockerError::Foreign(m) => Self::AlreadyExists(m),
            DockerError::Api(e) => Self::Internal(e.to_string()),
        }
    }
}
