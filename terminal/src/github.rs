//! GitHub activity: the same public feed the portfolio shows, served by the
//! `github-activity` pipeline. A background thread runs curl, so a slow network
//! never freezes the screen.

use std::process::{Command, Stdio};
use std::sync::mpsc::{self, Receiver};
use std::thread;
use std::time::Duration;

use serde::Deserialize;

use crate::util;

const URL: &str = "https://activity.fervzqz.tech/v1/activity?limit=50";
/// The API lets responses be cached for 30 s, so asking more often is useless.
const EVERY: Duration = Duration::from_secs(30);

#[derive(Clone, Debug, PartialEq, Deserialize)]
pub struct Event {
    pub id: String,
    #[serde(rename = "type")]
    pub kind: String,
    pub action: Option<String>,
    pub visibility: String,
    pub repository: String,
    pub message: Option<String>,
    pub title: Option<String>,
    pub sha: Option<String>,
    pub pr: Option<u64>,
    pub timestamp: String,
}

#[derive(Deserialize)]
struct Page {
    items: Vec<Event>,
}

impl Event {
    /// "commit", "PR merged", "PR opened"...
    pub fn label(&self) -> String {
        match &self.action {
            Some(a) => format!("PR {a}"),
            None => self.kind.clone(),
        }
    }

    /// Repository, commit or PR number, and text. Private events only have the first.
    pub fn text(&self) -> String {
        if self.visibility != "public" {
            return "private repository".into();
        }
        // Every repository in the feed has the same owner.
        let mut s = self.repository.rsplit('/').next().unwrap_or_default().to_string();
        if let Some(sha) = &self.sha {
            s.push_str(&format!(" {sha}"));
        }
        if let Some(n) = self.pr {
            s.push_str(&format!(" #{n}"));
        }
        if let Some(t) = self.message.as_ref().or(self.title.as_ref()) {
            s.push_str(&format!("  {t}"));
        }
        util::sanitize(&s)
    }
}

/// Events oldest first, like every other panel.
fn parse(body: &[u8]) -> Result<Vec<Event>, String> {
    let page: Page = serde_json::from_slice(body).map_err(|_| "unexpected response".to_string())?;
    let mut items = page.items;
    items.reverse();
    Ok(items)
}

fn fetch(url: &str) -> Result<Vec<Event>, String> {
    let out = Command::new("curl")
        .args(["-fsS", "--max-time", "10", "--", url])
        .stdin(Stdio::null())
        .output()
        .map_err(|e| format!("curl: {e}"))?;
    if !out.status.success() {
        let err = util::sanitize(&String::from_utf8_lossy(&out.stderr));
        return Err(err.lines().next().unwrap_or("curl failed").to_string());
    }
    parse(&out.stdout)
}

pub struct GitHub {
    rx: Receiver<Result<Vec<Event>, String>>,
}

impl GitHub {
    pub fn new() -> Self {
        let url = std::env::var("ACTIVITY_URL").unwrap_or_else(|_| URL.into());
        let (tx, rx) = mpsc::channel();
        thread::spawn(move || {
            // Ends when the receiver is gone.
            while tx.send(fetch(&url)).is_ok() {
                thread::sleep(EVERY);
            }
        });
        GitHub { rx }
    }

    /// The newest result since the last call, if any. Never blocks.
    pub fn poll(&self) -> Option<Result<Vec<Event>, String>> {
        self.rx.try_iter().last()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const BODY: &str = r#"{"items":[
      {"id":"3","type":"pull_request","action":"merged","visibility":"public","repository":"o/site","message":null,"title":"release: v1","sha":null,"pr":17,"url":"https://github.com/o/site/pull/17","timestamp":"2026-12-28T22:19:33Z"},
      {"id":"2","type":"commit","action":null,"visibility":"public","repository":"o/site","message":"feat: año","title":null,"sha":"fbde364","pr":null,"url":"https://github.com/o/site/commit/x","timestamp":"2026-12-28T22:18:19Z"},
      {"id":"1","type":"commit","action":null,"visibility":"private","repository":"Private repository","message":null,"title":null,"sha":null,"pr":null,"url":null,"timestamp":"2026-12-15T17:55:55Z"}
    ],"next_cursor":null}"#;

    #[test]
    fn feed_is_oldest_first() {
        let v = parse(BODY.as_bytes()).unwrap();
        let shown: Vec<_> = v.iter().map(|e| (e.label(), e.text())).collect();
        assert_eq!(
            shown,
            [
                ("commit".into(), "private repository".into()),
                ("commit".into(), "site fbde364  feat: año".into()),
                ("PR merged".into(), "site #17  release: v1".to_string()),
            ]
        );
    }

    #[test]
    fn bad_responses_are_errors() {
        assert!(parse(b"<html>").is_err());
        assert!(parse(br#"{"error":"unavailable"}"#).is_err());
        assert!(parse(br#"{"items":[],"next_cursor":null}"#).unwrap().is_empty());
    }
}
