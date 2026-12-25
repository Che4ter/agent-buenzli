//! Uses every crate that the stack README bans items of, so that Clippy loads it.

pub use reqwest as _reqwest;
pub use rustls as _rustls;
pub use tokio as _tokio;
pub use tracing as _tracing;
