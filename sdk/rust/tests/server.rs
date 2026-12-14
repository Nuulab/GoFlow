//! Run only against the disposable, stub-backed GoFlow server started by CI.
use goflow_client::{Client, GenerateRequest};
use serde_json::json;

#[tokio::test]
#[ignore = "requires a disposable local GoFlow server"]
async fn local_server() -> Result<(), Box<dyn std::error::Error>> {
    let url = format!(
        "http://127.0.0.1:{}",
        std::env::var("GOFLOW_TEST_PORT")?.parse::<u16>()?
    );
    let client = Client::new(&url, Some(std::env::var("GOFLOW_TEST_KEY")?))?;
    assert_eq!(client.health().await?.status, "ok");
    assert_eq!(client.ready().await?.status, "ready");
    let agent = client.create_agent("sdk-test").await?;
    assert!(client.agents().await?.iter().any(|a| a.id == agent.id));
    client.workflows().await?;
    client.webhooks().await?;
    let result = client
        .generate(&GenerateRequest {
            prompt: "hello".into(),
            ..Default::default()
        })
        .await?;
    assert!(result.text.contains("stub LLM"));
    let job = client
        .enqueue("ai_generate", json!({"prompt":"hello"}))
        .await?;
    assert!(!job.id.is_empty());
    client.memories("sdk-test").await?;
    let session = client.create_session(".").await?;
    assert!(!session.session_id.is_empty());
    client.prompt(&session.session_id, "hello").await?;
    client.run_workspace(None, "hello").await?;
    Ok(())
}
