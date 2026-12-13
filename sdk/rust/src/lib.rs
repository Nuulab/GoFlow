//! Async client for the GoFlow server. The base URL can include a reverse proxy prefix.
use reqwest::{Method, Url};
use serde::{Deserialize, Serialize, de::DeserializeOwned};
use serde_json::{Value, json};
use std::time::Duration;

#[derive(Clone)]
pub struct Client {
    http: reqwest::Client,
    base: Url,
    key: Option<String>,
}

#[derive(Debug)]
pub enum Error {
    InvalidUrl,
    Transport(reqwest::Error),
    Api { status: u16, message: String },
}
impl std::fmt::Display for Error {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            Self::InvalidUrl => write!(f, "invalid GoFlow URL"),
            Self::Transport(e) => write!(f, "{e}"),
            Self::Api { status, message } => write!(f, "GoFlow HTTP {status}: {message}"),
        }
    }
}
impl std::error::Error for Error {}
impl From<reqwest::Error> for Error {
    fn from(e: reqwest::Error) -> Self {
        Self::Transport(e)
    }
}

#[derive(Debug, Deserialize)]
pub struct Health {
    pub status: String,
    pub version: String,
}
#[derive(Debug, Deserialize)]
pub struct Agent {
    pub id: String,
    pub status: String,
    pub max_iterations: i32,
}
#[derive(Debug, Deserialize)]
pub struct Usage {
    pub input_tokens: u64,
    pub output_tokens: u64,
    pub total_tokens: u64,
    #[serde(default)]
    pub reasoning_tokens: u64,
    #[serde(default)]
    pub cache_read_tokens: u64,
    #[serde(default)]
    pub cache_write_tokens: u64,
}
#[derive(Debug, Serialize, Default)]
pub struct GenerateRequest {
    pub prompt: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub model: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub system: Option<String>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub messages: Vec<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub reasoning_effort: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub thinking_budget: Option<i32>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub prompt_cache: Option<String>,
}
#[derive(Debug, Deserialize)]
pub struct Generation {
    pub text: String,
    pub model: String,
    pub usage: Usage,
    pub output: Option<Value>,
}
#[derive(Debug, Deserialize)]
pub struct Webhook {
    pub id: String,
    pub path: String,
    pub target: String,
    pub enabled: bool,
}
#[derive(Debug, Deserialize)]
pub struct Workflow {
    pub id: String,
    pub name: String,
    pub status: String,
}
impl Client {
    pub fn new(base: &str, key: Option<String>) -> Result<Self, Error> {
        let base = Url::parse(&format!("{}/", base.trim_end_matches('/')))
            .map_err(|_| Error::InvalidUrl)?;
        if !matches!(base.scheme(), "http" | "https")
            || base.host_str().is_none()
            || base.query().is_some()
            || base.fragment().is_some()
            || !base.username().is_empty()
            || base.password().is_some()
        {
            return Err(Error::InvalidUrl);
        }
        Ok(Self {
            base,
            key,
            http: reqwest::Client::builder()
                .timeout(Duration::from_secs(120))
                .redirect(reqwest::redirect::Policy::none())
                .build()?,
        })
    }
    pub async fn request<T: DeserializeOwned>(
        &self,
        method: Method,
        path: &str,
        body: Option<Value>,
    ) -> Result<T, Error> {
        let url = self
            .base
            .join(path.trim_start_matches('/'))
            .map_err(|_| Error::InvalidUrl)?;
        if url.origin() != self.base.origin() || !url.path().starts_with(self.base.path()) {
            return Err(Error::InvalidUrl);
        }
        let mut req = self.http.request(method, url);
        if let Some(key) = &self.key {
            req = req.bearer_auth(key)
        }
        if let Some(data) = body {
            req = req.json(&data)
        }
        let res = req.send().await?;
        if !res.status().is_success() {
            let status = res.status().as_u16();
            let message = res
                .json::<Value>()
                .await
                .ok()
                .and_then(|v| v["error"].as_str().map(String::from))
                .unwrap_or_else(|| "request failed".into());
            return Err(Error::Api { status, message });
        }
        Ok(res.json().await?)
    }
    pub async fn health(&self) -> Result<Health, Error> {
        self.request(Method::GET, "health", None).await
    }
    pub async fn ready(&self) -> Result<Health, Error> {
        self.request(Method::GET, "ready", None).await
    }
    pub async fn agents(&self) -> Result<Vec<Agent>, Error> {
        #[derive(Deserialize)]
        struct List {
            agents: Vec<Agent>,
        }
        Ok(self
            .request::<List>(Method::GET, "api/agents", None)
            .await?
            .agents)
    }
    pub async fn create_agent(&self, id: &str) -> Result<Agent, Error> {
        self.request(Method::POST, "api/agents", Some(json!({"id":id})))
            .await
    }
    pub async fn generate(&self, input: &GenerateRequest) -> Result<Generation, Error> {
        self.request(Method::POST, "api/ai/generate", Some(json!(input)))
            .await
    }
    pub async fn workflows(&self) -> Result<Vec<Workflow>, Error> {
        self.request(Method::GET, "api/workflows", None).await
    }
    pub async fn webhooks(&self) -> Result<Vec<Webhook>, Error> {
        #[derive(Deserialize)]
        struct List {
            webhooks: Vec<Webhook>,
        }
        Ok(self
            .request::<List>(Method::GET, "api/webhooks", None)
            .await?
            .webhooks)
    }
}
#[derive(Debug, Deserialize)]
pub struct Embedding {
    pub embedding: Vec<f32>,
    pub usage: Usage,
}
#[derive(Debug, Deserialize)]
pub struct Job {
    pub id: String,
    pub status: String,
    pub attempts: u32,
}
#[derive(Debug, Deserialize)]
pub struct Session {
    pub session_id: String,
    pub model: String,
    pub running: bool,
    pub work_dir: String,
}
#[derive(Debug, Deserialize)]
pub struct Turn {
    pub text: String,
    pub usage: Usage,
    pub aborted: Option<bool>,
}
#[derive(Debug, Deserialize)]
pub struct Memory {
    pub id: String,
    pub text: String,
    pub user_id: Option<String>,
}
#[derive(Debug, Deserialize)]
pub struct WorkspaceTurn {
    pub session_id: String,
    pub turn: Value,
}

impl Client {
    pub async fn embed(&self, value: &str, dimensions: Option<u32>) -> Result<Embedding, Error> {
        self.request(
            Method::POST,
            "api/ai/embed",
            Some(json!({"value":value,"dimensions":dimensions})),
        )
        .await
    }
    pub async fn enqueue(&self, kind: &str, payload: Value) -> Result<Job, Error> {
        self.request(
            Method::POST,
            "api/queue/enqueue",
            Some(json!({"type":kind,"payload":payload})),
        )
        .await
    }
    pub async fn create_session(&self, work_dir: &str) -> Result<Session, Error> {
        self.request(
            Method::POST,
            "api/harness/sessions",
            Some(json!({"work_dir":work_dir})),
        )
        .await
    }
    pub async fn prompt(&self, session_id: &str, text: &str) -> Result<Turn, Error> {
        if session_id.is_empty()
            || matches!(session_id, "." | "..")
            || session_id.contains(['/', '\\'])
        {
            return Err(Error::InvalidUrl);
        }
        let mut url = self.base.clone();
        url.path_segments_mut()
            .map_err(|_| Error::InvalidUrl)?
            .pop_if_empty()
            .extend(["api", "harness", "sessions", session_id, "prompt"]);
        self.request(Method::POST, url.as_str(), Some(json!({"text":text})))
            .await
    }
    pub async fn memories(&self, user_id: &str) -> Result<Vec<Memory>, Error> {
        #[derive(Deserialize)]
        struct List {
            results: Vec<Memory>,
        }
        let mut url = self
            .base
            .join("api/memory/memories")
            .map_err(|_| Error::InvalidUrl)?;
        url.query_pairs_mut().append_pair("user_id", user_id);
        Ok(self
            .request::<List>(Method::GET, url.as_str(), None)
            .await?
            .results)
    }
    pub async fn run_workspace(
        &self,
        session_id: Option<&str>,
        message: &str,
    ) -> Result<WorkspaceTurn, Error> {
        self.request(
            Method::POST,
            "api/workspace/run",
            Some(json!({"session_id":session_id,"message":message})),
        )
        .await
    }
}
#[cfg(test)]
mod tests {
    use super::*;
    use std::io::{Read, Write};
    #[tokio::test]
    async fn credentials_and_errors() {
        let socket = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let c = Client::new(
            &format!("http://{}/prefix", socket.local_addr().unwrap()),
            Some("example".into()),
        )
        .unwrap();
        let server = std::thread::spawn(move || {
            for status in ["200 OK", "403 Forbidden"] {
                let (mut s, _) = socket.accept().unwrap();
                let mut buf = [0; 4096];
                let n = s.read(&mut buf).unwrap();
                let req = String::from_utf8_lossy(&buf[..n]).to_lowercase();
                assert!(req.contains("get /prefix/api/agents "));
                assert!(req.contains("authorization: bearer example"));
                write!(s,"HTTP/1.1 {status}\r\nConnection: close\r\nContent-Type: application/json\r\n\r\n{{\"agents\":[],\"error\":\"denied\"}}").unwrap();
            }
        });
        assert!(c.agents().await.unwrap().is_empty());
        assert!(matches!(
            c.agents().await,
            Err(Error::Api { status: 403, .. })
        ));
        assert!(matches!(
            c.request::<Value>(Method::GET, "https://example.org/", None)
                .await,
            Err(Error::InvalidUrl)
        ));
        server.join().unwrap();
    }
}
