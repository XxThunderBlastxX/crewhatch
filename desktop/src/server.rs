//! Talks to a Crewhatch server. GPUI has its own way of running things that
//! the network libraries don't know, so they run on tokio, on the side.
use crate::types::{Event, FileInfo};
use futures::StreamExt;
use reqwest::{Method, StatusCode, Url, header};
use serde::{Deserialize, de::DeserializeOwned};
use serde_json::{Value, json};
use std::sync::{Arc, OnceLock};
use std::time::Duration;
use tokio::runtime::Runtime;
use tokio::sync::mpsc;
use tokio_tungstenite::tungstenite::{self, client::IntoClientRequest};

fn net() -> &'static Runtime {
    static NET: OnceLock<Runtime> = OnceLock::new();
    NET.get_or_init(|| {
        tokio::runtime::Builder::new_multi_thread()
            .worker_threads(2)
            .enable_all()
            .build()
            .expect("couldn't start the network threads")
    })
}

/// Why something didn't work, in words for the person.
#[derive(Clone, Debug)]
pub struct Refused {
    /// The server's answer, or 0 when there was none.
    pub status: u16,
    pub message: String,
}

impl Refused {
    fn new(status: u16, message: &str) -> Self {
        Self {
            status,
            message: message.into(),
        }
    }
    fn unreachable() -> Self {
        Self::new(
            0,
            "Crewhatch can't be reached. Check the address and your connection, then try again.",
        )
    }
    fn stranger() -> Self {
        Self::new(0, "That address doesn't answer like a Crewhatch server.")
    }
}

/// Long enough for the largest file on a slow line.
const SLOW: Duration = Duration::from_secs(10 * 60);

#[derive(Clone)]
pub struct Server {
    /// Like `https://crew.example.com`, without a slash at the end.
    pub address: Arc<str>,
    /// `name=value`, or empty before signing in.
    pub cookie: Arc<str>,
    http: reqwest::Client,
}

fn here(host: &str) -> bool {
    host == "localhost" || host.ends_with(".localhost") || {
        let ip = host.trim_start_matches('[').trim_end_matches(']');
        ip.parse::<std::net::IpAddr>()
            .is_ok_and(|ip| ip.is_loopback())
    }
}

/// Turns what someone typed or pasted into the address of a server.
pub fn clean_address(typed: &str) -> Result<String, &'static str> {
    const ODD: &str = "Enter the address of your Crewhatch server, like crew.example.com.";
    let typed = typed.trim();
    if typed.is_empty() {
        return Err(ODD);
    }
    let parse = |text: &str| Url::parse(text).map_err(|_| ODD);
    let url = if typed.contains("://") {
        parse(typed)?
    } else {
        let mut url = parse(&format!("https://{typed}"))?;
        if url.host_str().is_some_and(here) {
            url = parse(&format!("http://{typed}"))?;
        }
        url
    };
    let host = url.host_str().ok_or(ODD)?;
    if !url.username().is_empty() || url.password().is_some() {
        return Err(ODD);
    }
    match url.scheme() {
        "https" => {}
        "http" if here(host) => {}
        // The password would cross the network for anyone to read.
        "http" => return Err("This address isn't encrypted. Use one that starts with https."),
        _ => return Err(ODD),
    }
    Ok(url.origin().ascii_serialization())
}

/// How a server lets people in.
#[derive(Deserialize)]
pub struct Ways {
    pub google: bool,
}

impl Server {
    pub fn new(address: &str, cookie: &str) -> Self {
        let http = reqwest::Client::builder()
            .user_agent(concat!("crewhatch-desktop/", env!("CARGO_PKG_VERSION")))
            .connect_timeout(Duration::from_secs(10))
            .timeout(Duration::from_secs(30))
            // The sign-in must never follow a redirect to somewhere else.
            .redirect(reqwest::redirect::Policy::none())
            .build()
            .expect("couldn't set up encryption");
        Self {
            address: address.into(),
            cookie: cookie.into(),
            http,
        }
    }

    async fn send(
        &self,
        method: Method,
        path: &str,
        body: Option<Value>,
    ) -> Result<(header::HeaderMap, Vec<u8>), Refused> {
        let mut ask = self.ask(method, path);
        if let Some(body) = body {
            ask = ask.json(&body);
        }
        Self::run(ask).await
    }

    fn ask(&self, method: Method, path: &str) -> reqwest::RequestBuilder {
        let ask = self
            .http
            .request(method, format!("{}/api{path}", self.address));
        if self.cookie.is_empty() {
            return ask;
        }
        ask.header(header::COOKIE, &*self.cookie)
    }

    async fn run(ask: reqwest::RequestBuilder) -> Result<(header::HeaderMap, Vec<u8>), Refused> {
        net()
            .spawn(async move {
                let answer = ask.send().await.map_err(|_| Refused::unreachable())?;
                let (status, headers) = (answer.status(), answer.headers().clone());
                let bytes = answer.bytes().await.map_err(|_| Refused::unreachable())?;
                if status.is_success() {
                    return Ok((headers, bytes.to_vec()));
                }
                Err(refusal(status, &bytes))
            })
            .await
            .map_err(|_| Refused::new(0, "Something went wrong in the app. Try again."))?
    }

    pub async fn call<T: DeserializeOwned>(
        &self,
        method: Method,
        path: &str,
        body: Option<Value>,
    ) -> Result<T, Refused> {
        let (_, bytes) = self.send(method, path, body).await?;
        let text: &[u8] = if bytes.is_empty() { b"null" } else { &bytes };
        serde_json::from_slice(text).map_err(|_| Refused::stranger())
    }

    pub async fn get<T: DeserializeOwned>(&self, path: &str) -> Result<T, Refused> {
        self.call(Method::GET, path, None).await
    }

    /// Like `get`, with words from a person in the address, made safe for it.
    pub async fn find<T: DeserializeOwned>(
        &self,
        path: &str,
        query: &[(&str, String)],
    ) -> Result<T, Refused> {
        let (_, bytes) = Self::run(self.ask(Method::GET, path).query(query)).await?;
        serde_json::from_slice(&bytes).map_err(|_| Refused::stranger())
    }

    pub async fn post<T: DeserializeOwned>(&self, path: &str, body: Value) -> Result<T, Refused> {
        self.call(Method::POST, path, Some(body)).await
    }

    /// Puts a file on the server. It belongs to no message until one is sent.
    pub async fn upload(
        &self,
        channel: &str,
        name: &str,
        bytes: Vec<u8>,
    ) -> Result<FileInfo, Refused> {
        let ask = self
            .ask(Method::POST, &format!("/channels/{channel}/files"))
            .query(&[("name", name)])
            .header(header::CONTENT_TYPE, "application/octet-stream")
            .timeout(SLOW)
            .body(bytes);
        let (_, bytes) = Self::run(ask).await?;
        serde_json::from_slice(&bytes).map_err(|_| Refused::stranger())
    }

    pub async fn download(&self, file: &str) -> Result<Vec<u8>, Refused> {
        let ask = self
            .ask(Method::GET, &format!("/files/{file}?download=1"))
            .timeout(SLOW);
        Ok(Self::run(ask).await?.1)
    }

    pub async fn delete(&self, path: &str) -> Result<(), Refused> {
        self.send(Method::DELETE, path, None).await.map(|_| ())
    }

    /// Asked before signing in, so a password never goes to some other site
    /// because of a typing mistake.
    pub async fn ways(&self) -> Result<Ways, Refused> {
        self.get("/auth/options").await.map_err(|e| {
            if e.status == 404 {
                return Refused::stranger();
            }
            e
        })
    }

    pub async fn sign_in(self, email: &str, password: &str) -> Result<Self, Refused> {
        let body = json!({ "email": email, "password": password });
        let (headers, _) = self.send(Method::POST, "/auth/login", Some(body)).await?;
        let cookie = headers
            .get_all(header::SET_COOKIE)
            .iter()
            .filter_map(|v| v.to_str().ok()?.split(';').next())
            .find(|c| c.starts_with("crewhatch=") || c.starts_with("__Host-crewhatch="))
            .ok_or_else(Refused::stranger)?;
        Ok(Self {
            cookie: cookie.into(),
            ..self
        })
    }

    /// Opens the live connection of a team. The list of events ends when the
    /// connection does, and dropping it closes the connection.
    pub async fn live(&self, team: &str) -> Result<mpsc::UnboundedReceiver<Event>, Refused> {
        let to = self.address.replacen("http", "ws", 1);
        let mut ask = format!("{to}/api/workspaces/{team}/ws")
            .into_client_request()
            .map_err(|_| Refused::unreachable())?;
        if let Ok(cookie) = header::HeaderValue::from_str(&self.cookie) {
            ask.headers_mut().insert(header::COOKIE, cookie);
        }
        net()
            .spawn(async move {
                let connect = tokio_tungstenite::connect_async(ask);
                let ws = match tokio::time::timeout(Duration::from_secs(15), connect).await {
                    Ok(Ok((ws, _))) => ws,
                    Ok(Err(tungstenite::Error::Http(answer))) => {
                        let body = answer.body().as_deref().unwrap_or_default();
                        return Err(refusal(answer.status(), body));
                    }
                    _ => return Err(Refused::unreachable()),
                };
                let (send, receive) = mpsc::unbounded_channel();
                tokio::spawn(listen(ws, send));
                Ok(receive)
            })
            .await
            .map_err(|_| Refused::unreachable())?
    }
}

/// The server checks every 25 seconds that someone is there. Without a sign of
/// it for this long the connection is gone, even if the system hasn't noticed.
const SILENCE: Duration = Duration::from_secs(70);

async fn listen<S>(
    mut ws: tokio_tungstenite::WebSocketStream<S>,
    send: mpsc::UnboundedSender<Event>,
) where
    S: tokio::io::AsyncRead + tokio::io::AsyncWrite + Unpin,
{
    loop {
        let next = tokio::select! {
            _ = send.closed() => break,
            next = tokio::time::timeout(SILENCE, ws.next()) => next,
        };
        let Ok(Some(Ok(message))) = next else { break };
        if let tungstenite::Message::Text(text) = message
            && let Some(event) = Event::read(&text)
            && send.send(event).is_err()
        {
            break;
        }
    }
    let _ = tokio::time::timeout(Duration::from_secs(2), ws.close(None)).await;
}

fn refusal(status: StatusCode, body: &[u8]) -> Refused {
    #[derive(Deserialize)]
    struct Said {
        error: String,
    }
    let message = match serde_json::from_slice::<Said>(body) {
        Ok(said) => said.error,
        Err(_) if status.is_redirection() => {
            "This address leads to another one. Enter the address your browser shows when you use Crewhatch.".into()
        }
        Err(_) if status.is_server_error() => {
            "The server has a problem right now. Try again in a minute.".into()
        }
        Err(_) => "The server refused this, without saying why.".into(),
    };
    Refused {
        status: status.as_u16(),
        message,
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use futures::SinkExt;
    use tokio::io::{AsyncReadExt, AsyncWriteExt};

    #[test]
    fn addresses() {
        for (typed, clean) in [
            ("crew.example.com", "https://crew.example.com"),
            (
                "  https://Crew.example.com/w/1/c/2?x=1 ",
                "https://crew.example.com",
            ),
            ("crew.example.com:8443/", "https://crew.example.com:8443"),
            ("localhost:8080", "http://localhost:8080"),
            ("127.0.0.1:8080", "http://127.0.0.1:8080"),
            ("[::1]:8080", "http://[::1]:8080"),
            ("http://crew.localhost", "http://crew.localhost"),
            ("https://localhost:8443", "https://localhost:8443"),
        ] {
            assert_eq!(clean_address(typed).as_deref(), Ok(clean), "{typed}");
        }
        for typed in [
            "",
            "   ",
            "http://crew.example.com",
            "http://localhost.example.com",
            "https://me:secret@crew.example.com",
            "ftp://crew.example.com",
            "file:///etc/passwd",
            "two words",
        ] {
            assert!(clean_address(typed).is_err(), "{typed}");
        }
    }

    /// Answers one request with exactly this, and gives back what was asked.
    async fn once(answer: &'static str) -> (String, tokio::task::JoinHandle<String>) {
        let door = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let at = format!("http://{}", door.local_addr().unwrap());
        let asked = tokio::spawn(async move {
            let (mut s, _) = door.accept().await.unwrap();
            let mut buf = vec![0; 8192];
            let mut n = 0;
            loop {
                n += s.read(&mut buf[n..]).await.unwrap();
                let text = String::from_utf8_lossy(&buf[..n]).to_string();
                let Some((head, body)) = text.split_once("\r\n\r\n") else {
                    continue;
                };
                let length = head
                    .lines()
                    .find_map(|l| {
                        l.to_lowercase()
                            .strip_prefix("content-length: ")?
                            .parse()
                            .ok()
                    })
                    .unwrap_or(0);
                if body.len() >= length {
                    s.write_all(answer.as_bytes()).await.unwrap();
                    return text;
                }
            }
        });
        (at, asked)
    }

    #[test]
    fn signs_in_and_reports_refusals() {
        net().block_on(async {
            let (at, asked) = once("HTTP/1.1 204 No Content\r\nset-cookie: other=1; Path=/\r\nset-cookie: crewhatch=abc; Path=/; HttpOnly\r\n\r\n").await;
            let s = Server::new(&at, "").sign_in("a@example.com", "pw").await.unwrap();
            assert_eq!(&*s.cookie, "crewhatch=abc");
            assert!(asked.await.unwrap().starts_with("POST /api/auth/login "));

            let (at, asked) = once("HTTP/1.1 200 OK\r\ncontent-length: 4\r\n\r\nnull").await;
            let _: Value = Server::new(&at, "crewhatch=abc").get("/me").await.unwrap();
            assert!(asked.await.unwrap().to_lowercase().contains("cookie: crewhatch=abc"));

            let (at, _) = once("HTTP/1.1 429 No\r\ncontent-length: 21\r\n\r\n{\"error\":\"Slow down\"}").await;
            let e = Server::new(&at, "").get::<Value>("/me").await.unwrap_err();
            assert_eq!((e.status, e.message.as_str()), (429, "Slow down"));

            // A redirect is reported, not followed with the sign-in.
            let (at, _) = once("HTTP/1.1 302 No\r\nlocation: http://127.0.0.1:1/\r\ncontent-length: 0\r\n\r\n").await;
            let e = Server::new(&at, "").ways().await.err().unwrap();
            assert_eq!(e.status, 302);

            let (at, _) = once("HTTP/1.1 200 OK\r\ncontent-length: 6\r\n\r\n<html>").await;
            let e = Server::new(&at, "").ways().await.err().unwrap();
            assert!(e.message.contains("doesn't answer like"));

            let e = Server::new("http://127.0.0.1:1", "").get::<Value>("/me").await.unwrap_err();
            assert_eq!(e.status, 0);
        });
    }

    #[test]
    fn files_go_up_and_come_down() {
        net().block_on(async {
            let (at, asked) = once("HTTP/1.1 201 OK\r\ncontent-length: 38\r\n\r\n{\"id\":\"f\",\"name\":\"a b&c.txt\",\"size\":2}").await;
            let s = Server::new(&at, "crewhatch=abc");
            let f = s.upload("c1", "a b&c.txt", b"hi".to_vec()).await.unwrap();
            assert_eq!((f.id.as_str(), f.size), ("f", 2));
            let asked = asked.await.unwrap();
            assert!(asked.starts_with("POST /api/channels/c1/files?name=a+b%26c.txt "));
            assert!(asked.to_lowercase().contains("cookie: crewhatch=abc") && asked.ends_with("hi"));

            let (at, _) = once("HTTP/1.1 200 OK\r\ncontent-length: 2\r\n\r\nhi").await;
            assert_eq!(Server::new(&at, "").download("f").await.unwrap(), b"hi");
        });
    }

    /// Needs the internet, so only on request: cargo test -- --ignored
    #[test]
    #[ignore]
    fn encrypted_addresses_connect() {
        net().block_on(async {
            let s = Server::new("https://example.com", "");
            assert_ne!(s.get::<Value>("/me").await.unwrap_err().status, 0);
            assert_ne!(s.live("t").await.err().unwrap().status, 0);
        });
    }

    #[test]
    fn live_events_arrive_and_end() {
        net().block_on(async {
            let door = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
            let at = format!("http://{}", door.local_addr().unwrap());
            tokio::spawn(async move {
                let (s, _) = door.accept().await.unwrap();
                let mut ws = tokio_tungstenite::accept_async(s).await.unwrap();
                for text in [r#"{"type":"new","data":1}"#, r#"{"type":"workspace"}"#] {
                    ws.send(tungstenite::Message::text(text)).await.unwrap();
                }
                ws.close(None).await.unwrap();
            });
            let mut events = Server::new(&at, "").live("t").await.unwrap();
            assert!(matches!(events.recv().await, Some(Event::Workspace)));
            assert!(events.recv().await.is_none());

            let (at, _) =
                once("HTTP/1.1 401 No\r\ncontent-length: 26\r\n\r\n{\"error\":\"Sign in first.\"}")
                    .await;
            assert_eq!(
                Server::new(&at, "").live("t").await.err().unwrap().status,
                401
            );
        });
    }
}
