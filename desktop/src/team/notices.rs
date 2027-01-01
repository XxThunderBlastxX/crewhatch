//! What is read, who needs us, and the system's pop-ups about it.
use super::*;
use crate::types::Notices;

/// Everything a pop-up needs to open the right place when it is clicked.
fn tag(team: &str, n: &Notice) -> SharedString {
    let thread = n.thread_id.as_deref().unwrap_or_default();
    format!("{team}/{}/{thread}/{}", n.channel_id, n.message_id).into()
}

/// The place and the message in a tag, if it is from this team.
fn untag(team: &str, tag: &str) -> Option<(Place, String)> {
    let parts: Vec<_> = tag.split('/').collect();
    let [from, channel, thread, message] = parts[..] else {
        return None;
    };
    (from == team).then(|| {
        let place = Place {
            channel: channel.into(),
            thread: (!thread.is_empty()).then(|| thread.into()),
        };
        (place, message.into())
    })
}

fn words(kind: &str, who: &str) -> String {
    match kind {
        "mention" => format!("{who} tagged you"),
        "reply" => format!("{who} replied in a thread"),
        "message" => format!("{who} wrote to you"),
        "answer" => format!("{who} answered you"),
        "approval" => format!("{who} needs your yes"),
        "job" => format!("Your coding job with {who} ended"),
        _ => who.into(),
    }
}

fn place(n: &Notice) -> Place {
    Place {
        channel: n.channel_id.clone(),
        thread: n.thread_id.clone(),
    }
}

impl Team {
    fn top(&self, place: &Place) -> i64 {
        let last = self.chats.get(place).and_then(|c| c.messages().last());
        let last = last.map_or(0, |m| m.seq);
        match &place.thread {
            Some(_) => last,
            None => self
                .channel(&place.channel)
                .map_or(last, |c| c.top_seq.max(last)),
        }
    }

    /// Whether there is something in a loaded chat to mark as read.
    pub(super) fn news(&self, at: &Place) -> bool {
        let Some(chat) = self.chats.get(at).filter(|c| c.history.is_some()) else {
            return false;
        };
        let read = match (&at.thread, self.channel(&at.channel)) {
            (None, Some(c)) => c.read_seq,
            _ => chat.read,
        };
        self.top(at) > read || self.notices.iter().any(|n| self.unseen(n, at))
    }

    fn unseen(&self, n: &Notice, at: &Place) -> bool {
        !n.read && place(n) == *at && !self.seen.contains(&n.id)
    }

    /// What is open counts as read while someone can see it.
    pub(super) fn mark_read(&mut self, window: &Window, cx: &mut Context<Self>) {
        if !window.is_window_active() {
            return;
        }
        for at in self.shown() {
            if self.news(&at) {
                self.mark_place(at, cx);
            }
        }
    }

    fn mark_place(&mut self, at: Place, cx: &mut Context<Self>) {
        let now = self.top(&at);
        let told: Vec<_> = self
            .notices
            .iter()
            .filter(|n| self.unseen(n, &at))
            .map(|n| n.id.clone())
            .collect();
        let any = !told.is_empty();
        self.seen.extend(told);
        let Some(chat) = self.chats.get_mut(&at) else {
            return;
        };
        let mut was = std::mem::replace(&mut chat.read, now);
        if at.thread.is_none()
            && let Some(c) = self.channel_mut(&at.channel)
        {
            was = std::mem::replace(&mut c.read_seq, now);
        }
        self.popups.retain(|(from, tag)| {
            if *from == at {
                cx.dismiss_system_notification(tag).detach();
            }
            *from != at
        });
        cx.notify();
        let server = self.server.clone();
        cx.spawn(async move |this, cx| {
            let body = json!({ "seq": now, "thread_id": at.thread });
            let path = format!("/channels/{}/read", at.channel);
            let told = server.post::<Value>(&path, body).await.is_ok();
            let _ = this.update(cx, |this, cx| {
                if told {
                    if any {
                        this.load_notices(cx);
                    }
                    return;
                }
                // Show it as unread again, as every other device does.
                if at.thread.is_none()
                    && let Some(c) = this.channel_mut(&at.channel)
                    && c.read_seq == now
                {
                    c.read_seq = was;
                }
                cx.notify();
            });
        })
        .detach();
    }

    pub(super) fn load_notices(&mut self, cx: &mut Context<Self>) {
        let (server, path) = (
            self.server.clone(),
            format!("/workspaces/{}/notices", self.id),
        );
        self.asked += 1;
        let asked = self.asked;
        cx.spawn(async move |this, cx| {
            let got: Result<Notices, Refused> = server.get(&path).await;
            let _ = this.update(cx, |this, cx| {
                // Only the newest answer counts.
                if let Ok(got) = got
                    && asked == this.asked
                {
                    this.notices = got.notices;
                    this.unread = got.unread;
                    cx.notify();
                }
            });
        })
        .detach();
    }

    fn read_all(&mut self, cx: &mut Context<Self>) {
        let server = self.server.clone();
        let path = format!("/workspaces/{}/notices/read", self.id);
        self.forget_popups(cx);
        cx.spawn(async move |this, cx| {
            let told = server.post::<Value>(&path, json!({})).await;
            let _ = this.update(cx, |this, cx| match told {
                Ok(_) => this.load_notices(cx),
                Err(e) => {
                    this.problem = Some(e.message.into());
                    cx.notify();
                }
            });
        })
        .detach();
    }

    fn who(&self, n: &Notice) -> SharedString {
        let bot = n.from_bot.as_ref().and_then(|id| self.bot(id));
        let person = n.from_user.as_ref().and_then(|id| self.member(id));
        bot.map(|b| b.name.clone())
            .or(person.map(|p| p.name.clone()))
            .unwrap_or("Someone who left".into())
    }

    fn title_of(&self, n: &Notice) -> String {
        let said = words(&n.kind, &self.who(n));
        match self.channel(&n.channel_id) {
            Some(c) if c.kind == "channel" => format!("{said} in #{}", c.name),
            _ => said,
        }
    }

    /// Someone needs us. Nothing pops up about what is on the screen already.
    pub(super) fn notify(&mut self, n: Notice, front: bool, cx: &mut Context<Self>) {
        self.load_notices(cx);
        let at = place(&n);
        if front && self.shown().contains(&at) {
            return;
        }
        let tag = tag(&self.id, &n);
        cx.show_system_notification(SystemNotification {
            tag: tag.clone(),
            title: self.title_of(&n).into(),
            body: n.body.clone(),
            actions: vec![],
        });
        self.popups.push((at, tag));
    }

    fn forget_popups(&mut self, cx: &mut Context<Self>) {
        for (_, tag) in self.popups.drain(..) {
            cx.dismiss_system_notification(&tag).detach();
        }
    }

    /// Nobody should read about this team in the system's list afterwards.
    pub(super) fn leave(&mut self, how: Leave, cx: &mut Context<Self>) {
        self.forget_popups(cx);
        cx.emit(how);
    }

    /// Clicking a pop-up opens what it is about.
    pub(super) fn listen_for_clicks(window: &Window, cx: &mut Context<Self>) {
        let (me, window) = (cx.weak_entity(), window.window_handle());
        cx.on_system_notification_response(move |clicked, cx| {
            let me = me.clone();
            let _ = window.update(cx, |_, window, cx| {
                window.activate_window();
                let _ = me.update(cx, |team, cx| {
                    if let Some((at, message)) = untag(&team.id, &clicked.tag) {
                        team.show_message(at, message, cx);
                    }
                });
            });
            cx.activate(true);
        });
    }

    pub(super) fn show_message(&mut self, at: Place, message: String, cx: &mut Context<Self>) {
        if self.channel(&at.channel).is_none() {
            self.problem = Some("That chat isn't here any more.".into());
            return cx.notify();
        }
        self.go(at.channel.clone(), cx);
        self.thread = None;
        if let Some(first) = &at.thread {
            self.go_thread(first.clone(), cx);
        }
        self.jump = Some((at, message));
        self.jumps = 0;
        self.try_jump(cx);
    }

    /// Scrolls to the message someone asked for, and goes back through the
    /// chat for one that isn't loaded yet.
    pub(super) fn try_jump(&mut self, cx: &mut Context<Self>) {
        // 25 pages of 200. Going further would take longer than anyone waits.
        const MOST: u32 = 25;
        let Some((at, message)) = self.jump.clone() else {
            return;
        };
        let Some(chat) = self.chats.get(&at) else {
            return;
        };
        let Some(history) = chat.history.as_ref().filter(|_| !chat.loading) else {
            return;
        };
        let all = &history.messages;
        let Some(i) = all.iter().position(|m| m.id == message) else {
            if history.more && at.thread.is_none() && self.jumps < MOST {
                self.jumps += 1;
                return self.load(at, cx);
            }
            self.jump = None;
            self.problem = Some("That message is too far back to jump to, or it's gone.".into());
            return cx.notify();
        };
        // The newest is in sight anyway, and the list keeps following there.
        if i + 1 < all.len() {
            chat.list.update(cx, |l, cx| {
                l.scroll_to_item(i + 1, cx);
            });
        }
        self.jump = None;
        self.lit = Some(message.clone());
        cx.notify();
        cx.spawn(async move |this, cx| {
            cx.background_executor()
                .timer(Duration::from_millis(2500))
                .await;
            let _ = this.update(cx, |this, cx| {
                if this.lit.as_ref() == Some(&message) {
                    this.lit = None;
                    cx.notify();
                }
            });
        })
        .detach();
    }

    pub(super) fn inbox_line(&self, cx: &mut Context<Self>) -> impl IntoElement {
        line(Line {
            key: "notices".into(),
            icon: Icon::new(Icons::Bell)
                .size(px(16.))
                .text_color(rgb(SOFT))
                .into_any_element(),
            name: "Notifications".into(),
            note: "",
            under: None,
            unread: self.unread > 0,
            active: self.inbox,
        })
        .on_click(cx.listener(|this, _, window, cx| {
            this.inbox = true;
            window.focus(&this.keys, cx);
            this.problem = None;
            this.load_notices(cx);
            cx.notify();
        }))
    }

    pub(super) fn inbox(&self, cx: &mut Context<Self>) -> AnyElement {
        let rows = self.notices.iter().map(|n| {
            let bot = n.from_bot.as_ref().and_then(|id| self.bot(id));
            let face = match bot {
                Some(b) => look::bot(self.role(b), Mood::Idle, 34.).into_any_element(),
                None => look::person(&self.who(n), 32.).into_any_element(),
            };
            let (at, message) = (place(n), n.message_id.clone());
            let title = self.title_of(n);
            let state = if n.read { "" } else { ", unread" };
            div()
                .id(ElementId::Name(format!("notice-{}", n.id).into()))
                .role(Aria::Button)
                .aria_label(format!("{title}{state}"))
                .tab_index(0)
                .flex()
                .gap_3()
                .px_5()
                .py_3()
                .border_b_1()
                .border_color(rgb(LINE))
                .hover(|s| s.bg(rgb(RAISED)))
                .focus_visible(|s| s.bg(rgb(NEST)))
                .child(face)
                .child(
                    div()
                        .flex_1()
                        .min_w_0()
                        .child(
                            div()
                                .flex()
                                .gap_2()
                                .child(
                                    div()
                                        .min_w_0()
                                        .truncate()
                                        .when(!n.read, |d| d.font_weight(FontWeight::SEMIBOLD))
                                        .child(title),
                                )
                                .child(
                                    div().flex_shrink_0().text_sm().text_color(rgb(SOFT)).child(
                                        local(n.created_at)
                                            .strftime("%-d %b, %-I:%M %p")
                                            .to_string(),
                                    ),
                                ),
                        )
                        .child(
                            div()
                                .text_sm()
                                .text_color(rgb(SOFT))
                                .line_clamp(2)
                                .child(n.body.clone()),
                        ),
                )
                .when(!n.read, |d| {
                    d.child(
                        div()
                            .mt_2()
                            .size(px(8.))
                            .flex_shrink_0()
                            .rounded_full()
                            .bg(rgb(YOLK)),
                    )
                })
                .on_click(cx.listener(move |this, _, _, cx| {
                    this.show_message(at.clone(), message.clone(), cx)
                }))
        });
        let rows: Vec<_> = rows.collect();
        div()
            .size_full()
            .flex()
            .flex_col()
            .child(
                div()
                    .flex()
                    .items_center()
                    .justify_between()
                    .h(px(56.))
                    .flex_shrink_0()
                    .pl_5()
                    .pr_3()
                    .border_b_1()
                    .border_color(rgb(LINE))
                    .child(
                        div()
                            .font_weight(FontWeight::SEMIBOLD)
                            .child("Notifications"),
                    )
                    .when(self.unread > 0, |d| {
                        d.child(
                            Button::new("read-all")
                                .secondary()
                                .small()
                                .label("Mark all as read")
                                .on_click(cx.listener(|this, _, _, cx| this.read_all(cx))),
                        )
                    }),
            )
            .children(
                self.problem
                    .clone()
                    .map(|p| div().px_5().py_2().child(look::problem(p))),
            )
            .when(rows.is_empty(), |d| {
                d.child(div().p_5().max_w(px(560.)).text_color(rgb(SOFT)).child(
                    "Nothing yet. You'll see it here when someone tags you, replies in your thread, or an AI teammate answers you or needs your yes.",
                ))
            })
            .child(
                div()
                    .id("notices")
                    .flex_1()
                    .min_h_0()
                    .overflow_y_scroll()
                    .children(rows),
            )
            .into_any_element()
    }
}

#[cfg(test)]
mod tests {
    use super::{Notice, Place, tag, untag, words};

    #[test]
    fn a_popup_knows_where_it_leads() {
        let mut n = Notice {
            channel_id: "c".into(),
            message_id: "m".into(),
            ..Default::default()
        };
        let found = untag("t", &tag("t", &n)).unwrap();
        assert!(found == (Place::channel("c"), "m".into()));
        n.thread_id = Some("f".into());
        let found = untag("t", &tag("t", &n)).unwrap();
        assert!(found == (Place::thread("c", "f"), "m".into()));
        assert!(untag("other", &tag("t", &n)).is_none());
        assert!(untag("t", "something else").is_none());
    }

    #[test]
    fn says_what_happened() {
        assert_eq!(words("mention", "Asha"), "Asha tagged you");
        assert_eq!(words("new-kind", "Asha"), "Asha");
    }
}
