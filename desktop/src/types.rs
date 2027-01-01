//! What the server sends. Everything has a default, so a newer server that
//! adds or drops a field doesn't break an older app.
use gpui_kit::SharedString;
use jiff::Timestamp;
use serde::{Deserialize, Deserializer};

/// Go writes an empty list as null.
fn list<'de, D: Deserializer<'de>, T: Deserialize<'de>>(d: D) -> Result<Vec<T>, D::Error> {
    Ok(Option::<Vec<T>>::deserialize(d)?.unwrap_or_default())
}

#[derive(Clone, Default, Deserialize)]
#[serde(default)]
pub struct Me {
    pub id: String,
    pub email: SharedString,
    #[serde(deserialize_with = "list")]
    pub workspaces: Vec<TeamName>,
}

#[derive(Clone, Default, Deserialize)]
#[serde(default)]
pub struct TeamName {
    pub id: String,
    pub name: SharedString,
}

#[derive(Default, Deserialize)]
#[serde(default)]
pub struct Catalog {
    #[serde(deserialize_with = "list")]
    pub roles: Vec<Role>,
}

#[derive(Clone, Default, Deserialize)]
#[serde(default)]
pub struct Role {
    pub id: String,
    pub title: SharedString,
    pub color: String,
}

#[derive(Clone, Default, Deserialize)]
#[serde(default)]
pub struct Workspace {
    pub name: SharedString,
    pub role: String,
    #[serde(deserialize_with = "list")]
    pub members: Vec<Member>,
    #[serde(deserialize_with = "list")]
    pub bots: Vec<Bot>,
    #[serde(deserialize_with = "list")]
    pub channels: Vec<Channel>,
}

#[derive(Clone, Default, Deserialize)]
#[serde(default)]
pub struct Member {
    pub id: String,
    pub name: SharedString,
    pub role: String,
    pub online: bool,
}

#[derive(Clone, Default, Deserialize)]
#[serde(default)]
pub struct Bot {
    pub id: String,
    pub role_id: String,
    pub name: SharedString,
    /// What follows the @ when someone tags it.
    pub handle: SharedString,
}

#[derive(Clone, Default, Deserialize)]
#[serde(default)]
pub struct Channel {
    pub id: String,
    pub kind: String,
    pub name: SharedString,
    pub topic: SharedString,
    pub read_seq: i64,
    pub top_seq: i64,
    #[serde(deserialize_with = "list")]
    pub user_ids: Vec<String>,
    #[serde(deserialize_with = "list")]
    pub bot_ids: Vec<String>,
    pub private: bool,
}

#[derive(Default, Deserialize)]
#[serde(default)]
pub struct Page {
    #[serde(deserialize_with = "list")]
    pub messages: Vec<Message>,
    pub more: bool,
    pub last_rev: i64,
}

#[derive(Clone, Default, Deserialize)]
#[serde(default)]
pub struct Message {
    pub id: String,
    pub channel_id: String,
    pub seq: i64,
    pub rev: i64,
    pub user_id: Option<String>,
    pub bot_id: Option<String>,
    /// What the app that sent it called it, before the server gave it an id.
    pub client_id: Option<String>,
    pub body: SharedString,
    pub status: String,
    pub created_at: Timestamp,
    pub thread_id: Option<String>,
    pub thread: Option<Thread>,
    pub job: Option<Job>,
    pub action: Option<Action>,
    pub request: Option<BotRequest>,
    #[serde(deserialize_with = "list")]
    pub notes: Vec<Note>,
    #[serde(deserialize_with = "list")]
    pub files: Vec<FileInfo>,
}

#[derive(Clone, Default, Deserialize)]
#[serde(default)]
pub struct Thread {
    pub replies: i64,
}

#[derive(Clone, Default, Deserialize)]
#[serde(default)]
pub struct Job {
    pub repo: String,
    pub task: String,
    pub status: String,
    pub summary: SharedString,
}

#[derive(Clone, Default, Deserialize)]
#[serde(default)]
pub struct Action {
    pub source: String,
    pub title: String,
    pub status: String,
}

#[derive(Clone, Default, Deserialize)]
#[serde(default)]
pub struct BotRequest {
    pub from_bot: String,
    pub to_bot: String,
    pub goal: String,
    pub status: String,
    pub answer: SharedString,
}

#[derive(Clone, Default, Deserialize)]
#[serde(default)]
pub struct Note {
    pub level: String,
    pub text: String,
}

#[derive(Clone, Default, Deserialize)]
#[serde(default)]
pub struct FileInfo {
    pub id: String,
    pub name: String,
    /// The type of a picture that can be shown, or nothing for other files.
    pub kind: String,
    pub size: i64,
    pub deleted: bool,
}

/// Someone needs us, or answered us.
#[derive(Clone, Default, Deserialize)]
#[serde(default)]
pub struct Notice {
    pub id: String,
    pub kind: String,
    pub channel_id: String,
    pub thread_id: Option<String>,
    pub message_id: String,
    pub from_user: Option<String>,
    pub from_bot: Option<String>,
    pub body: SharedString,
    pub read: bool,
    pub created_at: Timestamp,
}

#[derive(Default, Deserialize)]
#[serde(default)]
pub struct Notices {
    #[serde(deserialize_with = "list")]
    pub notices: Vec<Notice>,
    /// Of all of them, not only the ones in the list.
    pub unread: usize,
}

/// What comes over the live connection. Kinds this app has no screen for yet
/// are left out.
pub enum Event {
    Message(Box<Message>),
    /// The answer so far, always from its start.
    Partial {
        id: String,
        body: SharedString,
    },
    Presence {
        user_id: String,
        online: bool,
    },
    /// Something about the team changed: ask for it again.
    Workspace,
    Notify(Box<Notice>),
}

impl Event {
    pub fn read(text: &str) -> Option<Self> {
        #[derive(Deserialize)]
        struct Raw {
            #[serde(rename = "type")]
            kind: String,
            #[serde(default)]
            data: serde_json::Value,
        }
        #[derive(Deserialize)]
        struct Partial {
            id: String,
            body: SharedString,
        }
        #[derive(Deserialize)]
        struct Presence {
            user_id: String,
            online: bool,
        }
        let raw: Raw = serde_json::from_str(text).ok()?;
        Some(match raw.kind.as_str() {
            "message" => Self::Message(serde_json::from_value(raw.data).ok()?),
            "partial" => {
                let p: Partial = serde_json::from_value(raw.data).ok()?;
                Self::Partial {
                    id: p.id,
                    body: p.body,
                }
            }
            "presence" => {
                let p: Presence = serde_json::from_value(raw.data).ok()?;
                Self::Presence {
                    user_id: p.user_id,
                    online: p.online,
                }
            }
            "workspace" => Self::Workspace,
            "notify" => Self::Notify(serde_json::from_value(raw.data).ok()?),
            _ => return None,
        })
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_go_json() {
        let w: Workspace =
            serde_json::from_str(r#"{"name":"A","channels":null,"bots":[],"new_field":1}"#)
                .unwrap();
        assert!(w.channels.is_empty());
        let text = r#"{"type":"message","data":{"id":"m","seq":3,"rev":9,"user_id":null,"bot_id":"b",
            "body":"hi","created_at":"2026-12-31T10:20:30.123456+05:30","files":null}}"#;
        let Some(Event::Message(m)) = Event::read(text) else {
            panic!("not read")
        };
        assert_eq!((m.seq, m.rev, m.body.as_ref()), (3, 9, "hi"));
        let text = r#"{"type":"notify","data":{"kind":"reply","channel_id":"c","thread_id":"t",
            "message_id":"m","from_user":null,"from_bot":"b","body":"Done"}}"#;
        let Some(Event::Notify(n)) = Event::read(text) else {
            panic!("not read")
        };
        assert_eq!(
            (n.kind.as_str(), n.thread_id.as_deref()),
            ("reply", Some("t"))
        );
        assert!(Event::read(r#"{"type":"something-new","data":{}}"#).is_none());
        assert!(Event::read("not json").is_none());
    }
}
