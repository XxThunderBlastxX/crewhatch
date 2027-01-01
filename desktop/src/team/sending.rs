//! Sending messages. One shows at once, a little lighter, and stays until the
//! server has it. When it can't be sent, it says why and can be sent again.
use super::*;
use crate::compose::Name;
use crate::types::FileInfo;
use reqwest::StatusCode;

pub struct Unsent {
    /// Stays the same when it is sent again, so the server never has it twice.
    id: String,
    body: String,
    files: Vec<FileInfo>,
    at: Timestamp,
    problem: Option<SharedString>,
}

impl Unsent {
    /// Whether the server made this message from it.
    pub fn is(&self, m: &Message) -> bool {
        m.client_id.as_ref() == Some(&self.id)
    }
}

impl Chat {
    pub fn drop_unsent(&mut self, at: usize, cx: &mut Cx) {
        self.unsent.remove(at);
        let row = 1 + self.messages().len() + at;
        self.list.update(cx, |l, cx| {
            l.splice(row..row + 1, 0, cx);
            // The one after it may show its name now, and a thread without
            // replies says so under its first message.
            l.remeasure_items(row - 1..(row + 1).min(l.item_count()), cx);
        });
    }
}

impl Team {
    /// Everyone who can be tagged in a channel.
    pub(super) fn names(&self, channel: &str) -> Vec<Name> {
        let (Some(w), Some(c)) = (&self.w, self.channel(channel)) else {
            return vec![];
        };
        let bots = w.bots.iter().map(|b| Name {
            id: b.id.clone(),
            label: b.handle.clone(),
            title: self
                .roles
                .get(&b.role_id)
                .map(|r| r.title.clone())
                .unwrap_or_default(),
            role: Some(self.role(b).cloned().unwrap_or_default()),
        });
        let public = c.kind == "channel" && !c.private;
        let people = w
            .members
            .iter()
            .filter(|m| m.id != self.me.id)
            .filter(|m| c.user_ids.contains(&m.id) || (public && m.role != "guest"))
            .map(|m| Name {
                id: m.id.clone(),
                label: m.name.clone(),
                title: "".into(),
                role: None,
            });
        bots.chain(people).filter(|n| !n.label.is_empty()).collect()
    }

    /// Makes the message boxes of what is shown, and puts the keyboard in the
    /// one that was just opened.
    pub(super) fn prepare(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let shown = self.shown();
        for place in &shown {
            if self.chats.get(place).is_none_or(|c| c.composer.is_some()) {
                continue;
            }
            let Some(c) = self.channel(&place.channel) else {
                continue;
            };
            let hint: SharedString = match (&place.thread, c.kind.as_str()) {
                (Some(_), _) => "Reply. Type @ to tag a teammate".into(),
                (_, "channel") => format!("Message #{}", c.name).into(),
                _ => format!("Message {}", self.title(c).0).into(),
            };
            let (server, names) = (self.server.clone(), self.names(&place.channel));
            let channel = place.channel.clone();
            let composer = cx.new(|cx| Composer::new(server, channel, hint, names, window, cx));
            let at = place.clone();
            let watch = cx.subscribe(&composer, move |this, _, said, cx| match said {
                Said::Send { body, files } => {
                    this.send(at.clone(), body.clone(), files.clone(), cx)
                }
                Said::SignedOut => this.leave(Leave::SignedOut, cx),
            });
            if let Some(chat) = self.chats.get_mut(place) {
                chat.composer = Some((composer, watch));
            }
        }
        if self.focus
            && let Some(chat) = shown.last().and_then(|p| self.chats.get(p))
            && let Some((composer, _)) = &chat.composer
        {
            self.focus = false;
            let composer = composer.clone();
            window.defer(cx, move |window, cx| {
                composer.update(cx, |c, cx| c.focus(window, cx));
            });
        }
    }

    fn send(&mut self, place: Place, body: String, files: Vec<FileInfo>, cx: &mut Context<Self>) {
        let Some(chat) = self.chats.get_mut(&place) else {
            return;
        };
        chat.unsent.push(Unsent {
            id: uuid::Uuid::new_v4().to_string(),
            body,
            files,
            at: Timestamp::now(),
            problem: None,
        });
        chat.list.update(cx, |l, cx| {
            l.append(1, cx);
            let n = l.item_count();
            l.remeasure_items(n - 2..n - 1, cx);
            l.scroll_to_end(cx);
        });
        self.send_next(place, cx);
        cx.notify();
    }

    /// Sends one after another, so they arrive in the order they were written.
    fn send_next(&mut self, place: Place, cx: &mut Context<Self>) {
        let Some(chat) = self.chats.get_mut(&place) else {
            return;
        };
        if chat.sending {
            return;
        }
        let Some(next) = chat.unsent.iter().find(|u| u.problem.is_none()) else {
            return;
        };
        chat.sending = true;
        let id = next.id.clone();
        let files: Vec<_> = next.files.iter().map(|f| &f.id).collect();
        let body = json!({
            "body": next.body, "client_id": id, "thread_id": place.thread, "files": files,
        });
        let server = self.server.clone();
        cx.spawn(async move |this, cx| {
            let path = format!("/channels/{}/messages", place.channel);
            let sent: Result<Message, Refused> = server.post(&path, body).await;
            let _ = this.update(cx, |this, cx| {
                if let Some(chat) = this.chats.get_mut(&place) {
                    chat.sending = false;
                }
                match sent {
                    // This also takes it from the ones that aren't sent.
                    Ok(m) => this.take(m, cx),
                    Err(e) if e.status == StatusCode::UNAUTHORIZED => {
                        return this.leave(Leave::SignedOut, cx);
                    }
                    Err(e) => this.set_problem(&place, &id, Some(e.message.into()), cx),
                }
                this.send_next(place, cx);
                cx.notify();
            });
        })
        .detach();
    }

    fn set_problem(
        &mut self,
        place: &Place,
        id: &str,
        problem: Option<SharedString>,
        cx: &mut Context<Self>,
    ) {
        // Not there when the live connection brought it before the answer
        // was lost.
        if let Some(chat) = self.chats.get_mut(place)
            && let Some(at) = chat.unsent.iter().position(|u| u.id == id)
        {
            chat.unsent[at].problem = problem;
            let row = 1 + chat.messages().len() + at;
            chat.list.update(cx, |l, cx| {
                l.remeasure_items(row..row + 1, cx);
            });
        }
        cx.notify();
    }

    fn send_again(&mut self, place: Place, id: &str, cx: &mut Context<Self>) {
        self.set_problem(&place, id, None, cx);
        self.send_next(place, cx);
    }

    fn discard(&mut self, place: &Place, id: &str, cx: &mut Context<Self>) {
        if let Some(chat) = self.chats.get_mut(place)
            && let Some(at) = chat.unsent.iter().position(|u| u.id == id)
        {
            // Its files stay: should it have arrived after all, they belong to
            // it. Otherwise the server removes them after a day.
            chat.drop_unsent(at, cx);
        }
        cx.notify();
    }

    pub(super) fn unsent_row(
        &self,
        me: &Entity<Team>,
        place: &Place,
        chat: &Chat,
        at: usize,
    ) -> AnyElement {
        let Some(u) = chat.unsent.get(at) else {
            return div().into_any_element();
        };
        let as_message = |u: &Unsent| Message {
            user_id: Some(self.me.id.clone()),
            body: u.body.clone().into(),
            files: u.files.clone(),
            created_at: u.at,
            client_id: Some(u.id.clone()),
            ..Default::default()
        };
        let before = match at {
            0 => chat.messages().last().cloned(),
            _ => chat.unsent.get(at - 1).map(as_message),
        };
        let row = self.message(me, &as_message(u), before.as_ref(), place.thread.is_some());
        let button = |name: &str, label: &'static str| {
            Button::new(ElementId::Name(format!("{name}-{}", u.id).into()))
                .secondary()
                .small()
                .label(label)
        };
        let act = |what: fn(&mut Team, &Place, &str, &mut Context<Team>)| {
            let (me, place, id) = (me.clone(), place.clone(), u.id.clone());
            move |_: &ClickEvent, _: &mut Window, cx: &mut Cx| {
                me.update(cx, |team, cx| what(team, &place, &id, cx))
            }
        };
        div()
            .child(div().opacity(0.6).child(row))
            .children(u.problem.as_ref().map(|why| {
                div()
                    .pl(px(68.))
                    .pr_5()
                    .py_1()
                    .flex()
                    .flex_wrap()
                    .items_center()
                    .gap_2()
                    .text_sm()
                    .child(look::problem(format!("Not sent. {why}")).w_full())
                    .child(
                        button("again", "Send again").on_click(act(|team, place, id, cx| {
                            team.send_again(place.clone(), id, cx)
                        })),
                    )
                    .child(button("discard", "Delete").on_click(act(Team::discard)))
            }))
            .into_any_element()
    }
}
