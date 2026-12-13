# GoFlow for Rust

Add the local crate to a Rust 2024 application. From your application directory, run `cargo add --path "/path/to/goflow/sdk/rust"` using the actual checkout path. Use an async runtime such as Tokio.

```rust,no_run
use goflow_client::{Client, GenerateRequest};

async fn example() -> Result<(), goflow_client::Error> {
    let client = Client::new("http://localhost:8080", std::env::var("GOFLOW_API_KEY").ok())?;
    let result = client.generate(&GenerateRequest {
        prompt: "Summarize the deployment in one sentence".into(),
        ..Default::default()
    }).await?;
    println!("{}", result.text);
    Ok(())
}
```

The client exposes health, readiness, agents, workflows, webhooks, generation, embeddings, queue submission, coding sessions, workspace turns and memory reads. Use `request` for other JSON endpoints. It preserves reverse proxy prefixes, rejects cross-origin targets and disables redirects. API failures carry the HTTP status and server message. Generation uses the JSON endpoint. Streaming is outside this client's current coverage.

Enable coding sessions with `GOFLOW_HARNESS=1` when starting the server. See the [platform guide](../../PLATFORM.md) for provider and authentication settings.

Run `cargo test --locked` in this directory. The tests use a loopback server and need no API key.
