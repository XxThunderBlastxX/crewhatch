//! What teammates do: the text they write, and the cards for tools, coding
//! jobs and questions to each other, with the buttons to say yes, no or stop.
use super::*;
use crate::types::{Action, BotRequest, Job, JobEvent, JobEvents};
use gpui_kit::component::Disableable;
use gpui_kit::component::spinner::Spinner;
use std::collections::BTreeMap;

/// Something we asked the server to do.
pub enum Acting {
    Busy,
    Failed(SharedString),
}

/// What a coding job has done so far.
pub struct Progress {
    lines: BTreeMap<i64, JobEvent>,
    /// The server was asked since the last lost connection.
    pub asked: bool,
    loading: bool,
    problem: Option<SharedString>,
    scroll: ScrollHandle,
}

/// What the face beside a message shows.
pub fn mood(m: &Message) -> Mood {
    let waits = m.action.as_ref().is_some_and(|a| a.status == "waiting")
        || m.job.as_ref().is_some_and(|j| j.status == "proposed");
    match m.status.as_str() {
        _ if waits => Mood::Asking,
        "error" => Mood::Failed,
        _ => Mood::Idle,
    }
}

/// The heading of an action, and its details. The built-in Excel file writes a
/// line for each cell. Any other tool is shown exactly as it will be called,
/// because that is what someone says yes to.
fn details(a: &Action) -> (String, Vec<(String, String)>) {
    let mut lines = a.title.lines();
    let title = lines.next().unwrap_or_default();
    let mut fields: Vec<_> = lines
        .map(|l| {
            let (name, value) = l.split_once(": ").unwrap_or(("", l));
            (name.to_string(), value.to_string())
        })
        .collect();
    if fields.is_empty() {
        let show = |v: &Value| match v {
            Value::String(s) => s.clone(),
            v => serde_json::to_string_pretty(v).unwrap_or_default(),
        };
        fields = a.input.iter().map(|(k, v)| (k.clone(), show(v))).collect();
    }
    let mut letters = title.chars();
    let title = match letters.next() {
        Some(first) => first.to_uppercase().chain(letters).collect(),
        None => String::new(),
    };
    (title, fields)
}

/// Nobody can approve it after a day.
fn too_old(a: &Action, now: Timestamp) -> bool {
    a.status == "waiting" && now.duration_since(a.created_at).as_secs() > 24 * 3600
}

fn soft(text: impl Into<SharedString>) -> Div {
    div().text_color(rgb(SOFT)).child(text.into())
}

/// The box around a card, and its first line.
fn card(said: impl Into<SharedString>, color: u32, live: bool, who: String) -> Div {
    div()
        .mt_1()
        .max_w(px(680.))
        .p_3p5()
        .rounded(px(14.))
        .border_1()
        .border_color(rgb(LINE))
        .bg(rgb(RAISED))
        .child(
            div()
                .flex()
                .flex_wrap()
                .items_center()
                .gap_x_2()
                .text_sm()
                .children(live.then(|| Spinner::new().small()))
                .child(
                    div()
                        .font_weight(FontWeight::SEMIBOLD)
                        .text_color(rgb(color))
                        .child(said.into()),
                )
                .child(soft(who)),
        )
}

fn heading(text: impl Into<SharedString>) -> Div {
    div()
        .mt_1p5()
        .font_weight(FontWeight::MEDIUM)
        .child(text.into())
}

fn button(name: &str, id: &str, label: &'static str) -> Button {
    Button::new(ElementId::Name(format!("{name}-{id}").into()))
        .small()
        .label(label)
}

impl Team {
    /// Someone's name in the middle of a sentence.
    fn called(&self, id: &str) -> String {
        if id == self.me.id {
            return "you".into();
        }
        self.member(id)
            .map_or("someone who left".into(), |m| m.name.to_string())
    }

    /// Asks the server to do something about a card. What comes of it arrives
    /// as a change to the message, for everyone.
    fn act(&mut self, id: String, path: String, cx: &mut Context<Self>) {
        if matches!(self.acting.get(&id), Some(Acting::Busy)) {
            return;
        }
        self.acting.insert(id.clone(), Acting::Busy);
        self.remeasure(|m| is_about(m, &id), cx);
        let server = self.server.clone();
        cx.spawn(async move |this, cx| {
            let done = server.post::<Value>(&path, json!({})).await;
            let _ = this.update(cx, |this, cx| {
                match done {
                    Ok(_) => {
                        this.acting.remove(&id);
                    }
                    Err(e) if e.status == 401 => return this.leave(Leave::SignedOut, cx),
                    Err(e) => {
                        this.acting
                            .insert(id.clone(), Acting::Failed(e.message.into()));
                    }
                }
                this.remeasure(|m| is_about(m, &id), cx);
            });
        })
        .detach();
    }

    /// The buttons under a card, and why the last try didn't work.
    fn buttons(
        &self,
        me: &Entity<Team>,
        id: &str,
        list: Vec<(Button, String)>,
    ) -> impl IntoElement + use<> {
        let acting = self.acting.get(id);
        let busy = matches!(acting, Some(Acting::Busy));
        let list = list.into_iter().map(|(button, path)| {
            let (me, id) = (me.clone(), id.to_string());
            button.disabled(busy).on_click(move |_, _, cx| {
                me.update(cx, |team, cx| team.act(id.clone(), path.clone(), cx))
            })
        });
        div()
            .children(match acting {
                Some(Acting::Failed(why)) => {
                    Some(div().mt_2().text_sm().child(look::problem(why.clone())))
                }
                _ => None,
            })
            .child(div().mt_2p5().flex().gap_2().children(list))
    }

    fn is_unfolded(&self, key: &str, usual: bool) -> bool {
        self.unfolded.get(key).copied().unwrap_or(usual)
    }

    /// A line that opens and closes what is under it.
    fn fold(
        &self,
        me: &Entity<Team>,
        key: String,
        about: String,
        label: impl Into<SharedString>,
        open: bool,
    ) -> Button {
        let me = me.clone();
        Button::new(ElementId::Name(format!("fold-{key}").into()))
            .ghost()
            .small()
            .icon(if open {
                Icons::ChevronDown
            } else {
                Icons::ChevronRight
            })
            .label(label)
            .on_click(move |_, _, cx| {
                me.update(cx, |team, cx| {
                    team.unfolded.insert(key.clone(), !open);
                    team.remeasure(|m| is_about(m, &about), cx);
                })
            })
    }

    pub(super) fn body(&self, me: &Entity<Team>, m: &Message) -> AnyElement {
        if let Some(a) = &m.action {
            return self.action(me, a);
        }
        if let Some(j) = &m.job {
            return self.job(me, m, j);
        }
        let partial = self.partials.get(&m.id);
        if let Some(r) = &m.request {
            return self.request(me, m, r, partial);
        }
        if m.status == "working" {
            return match partial {
                Some(partial) => text::view(&m.id, partial).into_any_element(),
                None => soft("Writing an answer")
                    .id("writing")
                    .role(Aria::Status)
                    .aria_label("Writing an answer")
                    .into_any_element(),
            };
        }
        if m.body.is_empty() {
            return div().into_any_element();
        }
        div()
            .when(m.status == "error", |d| d.text_color(rgb(ALARM)))
            .child(text::view(&m.id, &m.body))
            .into_any_element()
    }

    /// Something a teammate did, or wants to do, with a tool.
    fn action(&self, me: &Entity<Team>, a: &Action) -> AnyElement {
        let old = too_old(a, Timestamp::now());
        let waiting = a.status == "waiting" && !old;
        let (said, color) = match a.status.as_str() {
            _ if old => ("Too old to approve", SOFT),
            "waiting" => ("Waiting for a yes", YOLK),
            "approved" => ("Approved", LEAF),
            "running" => ("Working", LEAF),
            "done" => ("Done", LEAF),
            "failed" => ("Didn't work", ALARM),
            "declined" => ("Declined", SOFT),
            _ => ("", SOFT),
        };
        let mut who = format!("{}, asked by {}", a.source, self.called(&a.requested_by));
        if let Some(by) = &a.decided_by {
            let how = match a.status.as_str() {
                "declined" => "declined",
                _ => "approved",
            };
            who += &format!(", {how} by {}", self.called(by));
        }
        let live = matches!(a.status.as_str(), "approved" | "running");
        let (title, fields) = details(a);
        // An Excel change already says what it did.
        let plain = a.status == "done" && a.title.contains('\n');
        let result = (!a.result.is_empty() && !plain).then(|| {
            div()
                .id(ElementId::Name(format!("result-{}", a.id).into()))
                .mt_2p5()
                .pt_2p5()
                .border_t_1()
                .border_color(rgb(LINE))
                .max_h(px(160.))
                .overflow_y_scroll()
                .text_sm()
                .text_color(rgb(if a.status == "failed" { ALARM } else { SOFT }))
                .child(a.result.clone())
        });
        let may = waiting && (a.requested_by == self.me.id || self.admin());
        card(said, color, live, who)
            .when(waiting, |d| d.border_color(rgb(YOLK)))
            .child(heading(title))
            .when(!fields.is_empty(), |d| {
                d.child(
                    div()
                        .id(ElementId::Name(format!("details-{}", a.id).into()))
                        .mt_1p5()
                        .max_h(px(290.))
                        .overflow_y_scroll()
                        .flex()
                        .flex_col()
                        .gap_1()
                        .children(fields.into_iter().map(|(name, value)| {
                            div()
                                .flex()
                                .gap_3()
                                .child(soft(name).w(px(120.)).flex_shrink_0())
                                .child(div().flex_1().min_w_0().child(value))
                        })),
                )
            })
            .children(result)
            .children(may.then(|| {
                let to = |what| format!("/actions/{}/{what}", a.id);
                self.buttons(
                    me,
                    &a.id,
                    vec![
                        (button("yes", &a.id, "Approve").primary(), to("approve")),
                        (button("no", &a.id, "Decline").outline(), to("decline")),
                    ],
                )
            }))
            .into_any_element()
    }

    fn job(&self, me: &Entity<Team>, m: &Message, j: &Job) -> AnyElement {
        let mine = j.requested_by == self.me.id;
        let who = self.called(&j.requested_by);
        let live = j.status == "running";
        let proposed = j.status == "proposed";
        let (said, color) = match j.status.as_str() {
            "proposed" if mine => ("Waiting for your go-ahead".into(), YOLK),
            "proposed" => (format!("Waiting for {who}"), YOLK),
            "queued" => ("Waiting for the computer".into(), SOFT),
            "running" => ("Working".into(), LEAF),
            "done" => ("Finished".into(), LEAF),
            "failed" => ("Didn't finish".into(), ALARM),
            "stopped" if j.started_at.is_none() => ("Not started".into(), SOFT),
            "stopped" => ("Stopped".into(), SOFT),
            _ => (String::new(), SOFT),
        };
        let agent = match j.agent.as_str() {
            "claude-code" => "Claude Code",
            "codex" => "Codex",
            "opencode" => "OpenCode",
            other => other,
        };
        let mut agent = agent.to_string();
        if !j.model.is_empty() {
            agent = format!("{agent}, {}", j.model);
        }
        if !j.effort.is_empty() {
            agent = format!("{agent}, {} effort", j.effort);
        }
        let changed = j.diffstat.lines().last().unwrap_or_default().trim();
        let to = |what| format!("/jobs/{}/{what}", j.id);
        let mut list = vec![];
        if proposed && mine {
            list.push((
                button("start", &j.id, "Start on my computer").primary(),
                to("start"),
            ));
            list.push((button("stop", &j.id, "Not now").outline(), to("stop")));
        } else if (live || j.status == "queued") && (mine || self.admin()) {
            list.push((button("stop", &j.id, "Stop").outline(), to("stop")));
        }
        let key = format!("job-{}", j.id);
        let open = self.is_unfolded(&key, live);
        card(
            said,
            color,
            live,
            format!("{agent} in {}, asked by {who}", j.repo),
        )
        .when(proposed && mine, |d| d.border_color(rgb(YOLK)))
        .child(
            heading(j.task.clone())
                .id(ElementId::Name(format!("task-{}", j.id).into()))
                // Nobody should approve a task they can't see the end of.
                .when(!proposed, |d| d.max_h(px(290.)).overflow_y_scroll()),
        )
        .when(!j.summary.is_empty(), |d| {
            d.child(div().mt_2().child(text::view(&m.id, &j.summary)))
        })
        .when(!j.branch.is_empty(), |d| {
            d.child(
                div()
                    .mt_2()
                    .flex()
                    .flex_wrap()
                    .items_center()
                    .gap_x_2()
                    .text_sm()
                    .child(
                        Icon::new(Icons::GitBranch)
                            .size(px(15.))
                            .text_color(rgb(SOFT)),
                    )
                    .child(j.branch.clone())
                    .child(soft(changed.to_string())),
            )
        })
        .when(j.status == "done" && j.branch.is_empty(), |d| {
            d.child(soft("No files were changed.").mt_2().text_sm())
        })
        .when(!list.is_empty(), |d| d.child(self.buttons(me, &j.id, list)))
        .when(!proposed, |d| {
            d.child(
                div()
                    .mt_2()
                    .flex()
                    .child(self.fold(me, key, j.id.clone(), "Progress", open)),
            )
            .when(open, |d| d.child(self.lines(j)))
        })
        .into_any_element()
    }

    fn lines(&self, j: &Job) -> AnyElement {
        let progress = self.jobs.get(&j.id);
        let empty = progress.is_none_or(|p| p.lines.is_empty());
        let note = match progress {
            Some(p) if p.problem.is_some() => None,
            Some(p) if empty && p.asked && !p.loading => Some(match j.status.as_str() {
                "running" => "Starting",
                "queued" => "It starts as soon as the computer is online.",
                _ => "Nothing was recorded.",
            }),
            _ if empty => Some("Loading"),
            _ => None,
        };
        div()
            .id(ElementId::Name(format!("lines-{}", j.id).into()))
            .mt_1()
            .max_h(px(300.))
            .overflow_y_scroll()
            .when_some(progress, |d, p| d.track_scroll(&p.scroll))
            .px_3()
            .py_2()
            .rounded(px(10.))
            .bg(rgb(NEST))
            .text_sm()
            .flex()
            .flex_col()
            .gap_1p5()
            .children(
                progress
                    .into_iter()
                    .flat_map(|p| p.lines.values())
                    .map(|l| {
                        let color = match l.kind.as_str() {
                            "text" => INK,
                            "error" => ALARM,
                            _ => SOFT,
                        };
                        div()
                            .flex_shrink_0()
                            .text_color(rgb(color))
                            .child(l.text.clone())
                    }),
            )
            .children(note.map(soft))
            .children(progress.and_then(|p| p.problem.clone()).map(look::problem))
            .into_any_element()
    }

    /// The job whose progress is shown but wasn't asked for yet.
    pub(super) fn missing_progress(&self, m: &Message) -> Option<String> {
        let j = m.job.as_ref().filter(|j| j.status != "proposed")?;
        let open = self.is_unfolded(&format!("job-{}", j.id), j.status == "running");
        let asked = self.jobs.get(&j.id).is_some_and(|p| p.asked);
        (open && !asked).then(|| j.id.clone())
    }

    pub(super) fn fetch_progress(&mut self, id: String, cx: &mut Context<Self>) {
        let job = self.jobs.entry(id.clone()).or_insert_with(|| Progress {
            lines: BTreeMap::new(),
            asked: false,
            loading: false,
            problem: None,
            scroll: ScrollHandle::new(),
        });
        if job.asked {
            return;
        }
        job.asked = true;
        job.loading = true;
        job.problem = None;
        let server = self.server.clone();
        cx.spawn(async move |this, cx| {
            let got: Result<JobEvents, Refused> = server.get(&format!("/jobs/{id}/events")).await;
            let _ = this.update(cx, |this, cx| {
                let Some(job) = this.jobs.get_mut(&id) else {
                    return;
                };
                job.loading = false;
                match got {
                    Ok(got) => {
                        job.scroll.scroll_to_bottom();
                        this.progress(got.events, cx);
                    }
                    Err(e) => job.problem = Some(e.message.into()),
                }
                this.remeasure(|m| is_about(m, &id), cx);
            });
        })
        .detach();
    }

    /// New lines of jobs. Those nobody looked at are asked for when needed.
    pub(super) fn progress(&mut self, lines: Vec<JobEvent>, cx: &mut Context<Self>) {
        for line in lines {
            let Some(job) = self.jobs.get_mut(&line.job_id) else {
                continue;
            };
            // Keeps showing the newest, unless someone scrolled up to read.
            let (at, most) = (job.scroll.offset().y, job.scroll.max_offset().y);
            if at.abs() + px(30.) >= most.abs() {
                job.scroll.scroll_to_bottom();
            }
            let id = line.job_id.clone();
            job.lines.insert(line.n, line);
            self.remeasure(|m| is_about(m, &id), cx);
        }
    }

    /// One AI teammate asking another. Everyone in the chat can follow it.
    fn request(
        &self,
        me: &Entity<Team>,
        m: &Message,
        r: &BotRequest,
        partial: Option<&SharedString>,
    ) -> AnyElement {
        let live = r.status == "working";
        let (said, color) = match r.status.as_str() {
            "working" => ("Working on it", LEAF),
            "question" => ("Asked a question back", SOFT),
            "done" => ("Answered", LEAF),
            "declined" => ("Declined", SOFT),
            "failed" => ("Didn't work", ALARM),
            "stopped" if !r.question.is_empty() && r.reply.is_empty() => {
                ("Question left open", SOFT)
            }
            "stopped" => ("Stopped", SOFT),
            _ => ("", SOFT),
        };
        let name = |id: &str, other: &str| {
            self.bot(id)
                .map_or(other.to_string(), |b| b.name.to_string())
        };
        let (from, to) = (
            name(&r.from_bot, "A teammate"),
            name(&r.to_bot, "a teammate"),
        );
        let mut who = format!("{from} asked {to}");
        if r.reused {
            who += ", who answered this a few minutes ago";
        }
        let key = format!("ask-{}", r.id);
        let open = self.is_unfolded(&key, false);
        let more = !r.context.is_empty() || !r.wants.is_empty();
        let part = |name: &'static str, text: &str| {
            (!text.is_empty()).then(|| {
                div()
                    .mt_1()
                    .text_sm()
                    .child(soft(name))
                    .child(text.to_string())
            })
        };
        let says = |name: &str, text: &str| {
            (!text.is_empty()).then(|| {
                let line = format!("{name}: {text}");
                let bold = HighlightStyle {
                    font_weight: Some(FontWeight::SEMIBOLD),
                    ..Default::default()
                };
                StyledText::new(line).with_highlights([(0..name.len() + 1, bold)])
            })
        };
        let answer = if live {
            partial.cloned().unwrap_or_default()
        } else {
            r.answer.clone()
        };
        let feeling = match r.status.as_str() {
            "failed" => Mood::Failed,
            "question" => Mood::Asking,
            _ => Mood::Idle,
        };
        let face = self
            .bot(&r.to_bot)
            .map(|b| look::bot(self.role(b), feeling, 28.));
        let under = || div().mt_2p5().pt_2p5().border_t_1().border_color(rgb(LINE));
        card(said, color, live, who)
            .child(heading(r.goal.clone()))
            .when(more, |d| {
                let label = format!("What {from} wrote");
                d.child(
                    div()
                        .mt_1()
                        .flex()
                        .child(self.fold(me, key, r.id.clone(), label, open)),
                )
            })
            .when(more && open, |d| {
                d.children(part("Context", &r.context))
                    .children(part("Give back", &r.wants))
            })
            .when(!r.question.is_empty(), |d| {
                d.child(
                    under()
                        .children(says(&to, &r.question))
                        .children(says(&from, &r.reply)),
                )
            })
            .when(!answer.is_empty(), |d| {
                d.child(
                    under().flex().gap_2p5().children(face).child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .when(r.status == "failed", |d| d.text_color(rgb(ALARM)))
                            .child(text::view(&m.id, &answer)),
                    ),
                )
            })
            .into_any_element()
    }

    /// Under the message that set teammates to work: ends every step at once.
    pub(super) fn task_line(&self, me: &Entity<Team>, m: &Message) -> Option<AnyElement> {
        let t = m.task.as_ref()?;
        if t.status == "stopped" {
            let by = t.stopped_by.as_deref().unwrap_or_default();
            let line = soft(format!("Stopped by {}", self.called(by)));
            return Some(line.mt_1().text_sm().into_any_element());
        }
        if t.status != "running" || (t.requested_by != self.me.id && !self.admin()) {
            return None;
        }
        let stop = button("stop-task", &t.id, "Stop")
            .outline()
            .icon(Icons::Square);
        let path = format!("/tasks/{}/stop", t.id);
        Some(
            self.buttons(me, &t.id, vec![(stop, path)])
                .into_any_element(),
        )
    }
}

/// Whether a message shows this action, job, request or task.
fn is_about(m: &Message, id: &str) -> bool {
    [
        m.action.as_ref().map(|a| &a.id),
        m.job.as_ref().map(|j| &j.id),
        m.request.as_ref().map(|r| &r.id),
        m.task.as_ref().map(|t| &t.id),
    ]
    .into_iter()
    .flatten()
    .any(|x| x == id)
}

#[cfg(test)]
mod tests {
    use super::{details, mood, too_old};
    use crate::look::Mood;
    use crate::types::{Action, Message};
    use jiff::{Timestamp, ToSpan};

    #[test]
    fn shows_all_that_gets_approved() {
        let mut a = Action {
            title: "add a row to Leave\nName: Priya\nNote: from: HR".into(),
            ..Default::default()
        };
        let pair = |a: &str, b: &str| (a.to_string(), b.to_string());
        let (title, fields) = details(&a);
        assert_eq!(title, "Add a row to Leave");
        assert_eq!(fields, [pair("Name", "Priya"), pair("Note", "from: HR")]);
        a.title = "send_mail".into();
        a.input = serde_json::from_str(r#"{"to":"a@b.c","copies":[1]}"#).unwrap();
        let (_, fields) = details(&a);
        assert!(fields.contains(&pair("to", "a@b.c")));
        assert!(fields.contains(&pair("copies", "[\n  1\n]")));
    }

    #[test]
    fn nobody_approves_after_a_day() {
        let now = Timestamp::now();
        let mut a = Action {
            status: "waiting".into(),
            created_at: now - 23.hours(),
            ..Default::default()
        };
        assert!(!too_old(&a, now));
        a.created_at = now - 25.hours();
        assert!(too_old(&a, now));
        a.status = "done".into();
        assert!(!too_old(&a, now));
    }

    #[test]
    fn faces_show_what_happens() {
        let mut m = Message {
            status: "error".into(),
            ..Default::default()
        };
        assert_eq!(mood(&m), Mood::Failed);
        m.action = Some(Action {
            status: "waiting".into(),
            ..Default::default()
        });
        assert_eq!(mood(&m), Mood::Asking);
    }
}
