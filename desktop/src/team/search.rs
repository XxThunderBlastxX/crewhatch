//! Finding chats, messages and files, and going there. The text box keeps the
//! keyboard, and the arrow keys move through what was found.
use super::*;
use crate::compose::starts_with;
use crate::types::{Found, FoundFile, Results};
use gpui_kit::component::Size;
use gpui_kit::component::checkbox::Checkbox;
use gpui_kit::component::input::{Input, InputEvent, InputState};
use std::ops::Range;

pub struct Searching {
    input: Entity<InputState>,
    /// What the results are for.
    words: String,
    /// Only in the open chat.
    here: bool,
    messages: Vec<Found>,
    files: Vec<FoundFile>,
    more: bool,
    loading: bool,
    /// An answer came for these words.
    done: bool,
    problem: Option<SharedString>,
    /// Which of the results the keys are at.
    at: usize,
    scroll: ScrollHandle,
    asked: u32,
    _watch: Subscription,
}

#[derive(Clone, PartialEq, Debug)]
enum Goal {
    Chat(String),
    Bot(String),
    Person(String),
}

#[derive(Clone)]
struct Jump {
    goal: Goal,
    name: SharedString,
    about: SharedString,
}

enum Row {
    Title(&'static str),
    Jump(Jump),
    File(FoundFile),
    Message(Found),
}

/// A name that starts with the words comes first, then one that has them, then
/// one whose description has them.
fn best(all: Vec<Jump>, words: &str) -> Vec<Jump> {
    let words = words.to_lowercase();
    let rank = |j: &Jump| match j.name.to_lowercase().find(&words) {
        Some(0) => Some(0),
        Some(_) => Some(1),
        None if j.about.to_lowercase().contains(&words) => Some(2),
        None => None,
    };
    let mut found: Vec<_> = all
        .into_iter()
        .filter_map(|j| Some((rank(&j)?, j)))
        .collect();
    found.sort_by_key(|(rank, _)| *rank);
    let most = if words.is_empty() { 8 } else { 5 };
    found.into_iter().take(most).map(|(_, j)| j).collect()
}

/// Where the words are in a text.
fn marked(text: &str, words: &str) -> Vec<Range<usize>> {
    let words: Vec<_> = words.split_whitespace().collect();
    let mut found = vec![];
    let mut from = 0;
    for (at, _) in text.char_indices() {
        if at < from {
            continue;
        }
        let longest = words
            .iter()
            .filter_map(|w| starts_with(&text[at..], w))
            .max();
        if let Some(n) = longest {
            found.push(at..at + n);
            from = at + n;
        }
    }
    found
}

fn with_marks(text: &SharedString, words: &str) -> StyledText {
    let style = HighlightStyle {
        color: Some(rgb(YOLK).into()),
        font_weight: Some(FontWeight::SEMIBOLD),
        ..Default::default()
    };
    StyledText::new(text.clone())
        .with_highlights(marked(text, words).into_iter().map(|r| (r, style)))
}

impl Team {
    pub(super) fn search(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.searching.is_some() {
            return self.stop_searching(window, cx);
        }
        let input = cx.new(|cx| {
            InputState::new(window, cx).placeholder("A chat, words in messages, or a file's name")
        });
        let watch =
            cx.subscribe_in(
                &input,
                window,
                |this, _, event: &InputEvent, window, cx| match event {
                    InputEvent::Change => this.typed(Duration::from_millis(250), cx),
                    InputEvent::PressEnter { .. } => this.open_result(None, window, cx),
                    _ => {}
                },
            );
        input.update(cx, |i, cx| i.focus(window, cx));
        self.searching = Some(Searching {
            input,
            words: String::new(),
            here: false,
            messages: vec![],
            files: vec![],
            more: false,
            loading: false,
            done: false,
            problem: None,
            at: 0,
            scroll: ScrollHandle::new(),
            asked: 0,
            _watch: watch,
        });
        cx.notify();
    }

    fn stop_searching(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.searching = None;
        if self.inbox || self.open.is_none() {
            window.focus(&self.keys, cx);
        } else {
            self.focus = true;
        }
        cx.notify();
    }

    /// Searches a moment after the last key.
    fn typed(&mut self, wait: Duration, cx: &mut Context<Self>) {
        let Some(s) = &mut self.searching else { return };
        s.asked += 1;
        s.at = 0;
        s.scroll.scroll_to_item(0);
        let asked = s.asked;
        cx.notify();
        cx.spawn(async move |this, cx| {
            cx.background_executor().timer(wait).await;
            let _ = this.update(cx, |this, cx| {
                let Some(s) = this.searching.as_mut().filter(|s| s.asked == asked) else {
                    return;
                };
                s.words = s.input.read(cx).value().trim().to_string();
                s.problem = None;
                s.done = false;
                if s.words.is_empty() {
                    s.messages.clear();
                    s.files.clear();
                    s.more = false;
                    return cx.notify();
                }
                this.find(None, cx);
            });
        })
        .detach();
    }

    /// Asks the server, from the start or for what is older.
    fn find(&mut self, before: Option<i64>, cx: &mut Context<Self>) {
        let server = self.server.clone();
        let path = format!("/workspaces/{}/search", self.id);
        let open = self.open.clone();
        let Some(s) = &mut self.searching else { return };
        s.loading = true;
        let asked = s.asked;
        let mut query = vec![("q", s.words.clone())];
        query.extend(open.filter(|_| s.here).map(|id| ("channel", id)));
        query.extend(before.map(|n| ("before", n.to_string())));
        cx.notify();
        cx.spawn(async move |this, cx| {
            let got: Result<Results, Refused> = server.find(&path, &query).await;
            let _ = this.update(cx, |this, cx| {
                let Some(s) = this.searching.as_mut().filter(|s| s.asked == asked) else {
                    return;
                };
                s.loading = false;
                match got {
                    Ok(got) => {
                        if before.is_none() {
                            s.messages.clear();
                            s.files = got.files;
                        }
                        s.messages.extend(got.messages);
                        s.more = got.more;
                        s.done = true;
                    }
                    Err(e) => s.problem = Some(e.message.into()),
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn jump_list(&self, words: &str) -> Vec<Jump> {
        let Some(w) = &self.w else { return vec![] };
        let guest = w.role == "guest";
        let channels = w.channels.iter().filter(|c| c.kind == "channel");
        let mut all: Vec<_> = channels
            .map(|c| Jump {
                goal: Goal::Chat(c.id.clone()),
                name: c.name.clone(),
                about: c.topic.clone(),
            })
            .collect();
        if !guest {
            all.extend(w.bots.iter().map(|b| Jump {
                goal: Goal::Bot(b.id.clone()),
                name: b.name.clone(),
                about: self.role(b).map(|r| r.title.clone()).unwrap_or_default(),
            }));
            let people = w.members.iter();
            all.extend(
                people
                    .filter(|m| m.id != self.me.id && m.role != "guest")
                    .map(|m| Jump {
                        goal: Goal::Person(m.id.clone()),
                        name: m.name.clone(),
                        about: "".into(),
                    }),
            );
        }
        best(all, words)
    }

    /// Everything found, in the order it is shown.
    fn found(&self, cx: &Cx) -> Vec<Row> {
        let Some(s) = &self.searching else {
            return vec![];
        };
        let typed = s.input.read(cx).value();
        let jumps = self.jump_list(typed.trim());
        let mut rows = vec![];
        let part = |title, list: Vec<Row>, rows: &mut Vec<Row>| {
            if !list.is_empty() {
                rows.push(Row::Title(title));
                rows.extend(list);
            }
        };
        part(
            "Jump to",
            jumps.into_iter().map(Row::Jump).collect(),
            &mut rows,
        );
        let files = s.files.iter().cloned().map(Row::File).collect();
        part("Files", files, &mut rows);
        let messages = s.messages.iter().cloned().map(Row::Message).collect();
        part("Messages", messages, &mut rows);
        rows
    }

    fn step(&mut self, by: isize, cx: &mut Context<Self>) {
        let rows = self.found(cx);
        // Where each result is among the rows, which also have titles.
        let stops: Vec<_> = rows
            .iter()
            .enumerate()
            .filter(|(_, r)| !matches!(r, Row::Title(_)))
            .map(|(i, _)| i)
            .collect();
        let Some(s) = &mut self.searching else { return };
        if stops.is_empty() {
            return;
        }
        s.at = s.at.saturating_add_signed(by).min(stops.len() - 1);
        s.scroll
            .scroll_to_item(if s.at == 0 { 0 } else { stops[s.at] });
        cx.notify();
    }

    /// Goes to a result: the one that was clicked, or where the keys are.
    fn open_result(&mut self, at: Option<usize>, window: &mut Window, cx: &mut Context<Self>) {
        let Some(s) = &self.searching else { return };
        let at = at.unwrap_or(s.at);
        let rows = self.found(cx).into_iter();
        let chosen = rows.filter(|r| !matches!(r, Row::Title(_))).nth(at);
        let Some(chosen) = chosen else { return };
        self.stop_searching(window, cx);
        let place = |channel, thread| Place { channel, thread };
        match chosen {
            Row::Jump(j) => match j.goal {
                Goal::Chat(id) => {
                    self.go(id, cx);
                    self.mark_read(window, cx);
                }
                Goal::Bot(id) => self.talk_to(Some(id), None, window, cx),
                Goal::Person(id) => self.talk_to(None, Some(id), window, cx),
            },
            Row::File(f) => self.show_message(place(f.channel_id, f.thread_id), f.message_id, cx),
            Row::Message(m) => self.show_message(place(m.channel_id, m.thread_id), m.id, cx),
            Row::Title(_) => {}
        }
    }

    fn place_name(&self, channel: &str) -> String {
        match self.channel(channel) {
            Some(c) if c.kind == "channel" => format!("#{}", c.name),
            Some(c) => format!("your chat with {}", self.title(c).0),
            None => String::new(),
        }
    }

    pub(super) fn search_line(&self, cx: &mut Context<Self>) -> impl IntoElement {
        let keys = if cfg!(target_os = "macos") {
            "⌘K"
        } else {
            "Ctrl+K"
        };
        line(Line {
            key: "search".into(),
            icon: Icon::new(Icons::Search)
                .size(px(16.))
                .text_color(rgb(SOFT))
                .into_any_element(),
            name: "Search".into(),
            note: "",
            under: None,
            unread: false,
            active: false,
        })
        .child(div().text_sm().text_color(rgb(SOFT)).child(keys))
        .on_click(cx.listener(|this, _, window, cx| this.search(window, cx)))
    }

    /// One result, without what makes it clickable.
    fn result(&self, row: &Row, words: &str) -> (String, Div) {
        let soft = |text: String| div().text_sm().text_color(rgb(SOFT)).child(text);
        let icon = |name| {
            Icon::new(name)
                .size(px(16.))
                .text_color(rgb(SOFT))
                .into_any_element()
        };
        let date = |t: Timestamp| local(t).strftime("%-d %b %Y").to_string();
        let base = div().flex().gap_3().px_3().py_2();
        let side = |e: AnyElement| {
            div()
                .w(px(34.))
                .flex_shrink_0()
                .flex()
                .justify_center()
                .child(e)
        };
        match row {
            Row::Title(_) => (String::new(), div()),
            Row::Jump(j) => {
                let face = match &j.goal {
                    Goal::Chat(id) if self.channel(id).is_some_and(|c| c.private) => {
                        icon(Icons::Lock)
                    }
                    Goal::Chat(_) => icon(Icons::Hash),
                    Goal::Bot(id) => {
                        let role = self.bot(id).and_then(|b| self.role(b));
                        look::bot(role, Mood::Idle, 28.).into_any_element()
                    }
                    Goal::Person(_) => look::person(&j.name, 24.).into_any_element(),
                };
                let row = base
                    .items_center()
                    .child(side(face))
                    .child(div().flex_shrink_0().child(j.name.clone()))
                    .child(soft(j.about.to_string()).min_w_0().truncate());
                (j.name.to_string(), row)
            }
            Row::File(f) => {
                let from = self.member(&f.user_id).map(|m| m.name.to_string());
                let about = format!(
                    "{}, from {} in {}, {}",
                    bytes(f.size),
                    from.unwrap_or("someone who left".into()),
                    self.place_name(&f.channel_id),
                    date(f.sent_at),
                );
                let label = format!("{}, {about}", f.name);
                let row = base.child(side(icon(Icons::File))).child(
                    div()
                        .flex_1()
                        .min_w_0()
                        .child(div().truncate().child(with_marks(&f.name, words)))
                        .child(soft(about)),
                );
                (label, row)
            }
            Row::Message(m) => {
                let bot = m.bot_id.as_ref().and_then(|id| self.bot(id));
                let person = m.user_id.as_ref().and_then(|id| self.member(id));
                let name = bot
                    .map(|b| b.name.clone())
                    .or(person.map(|p| p.name.clone()))
                    .unwrap_or("Someone who left".into());
                let face = match bot {
                    Some(b) => look::bot(self.role(b), Mood::Idle, 34.).into_any_element(),
                    None => look::person(&name, 30.).into_any_element(),
                };
                let thread = if m.thread_id.is_some() {
                    ", in a thread"
                } else {
                    ""
                };
                let about = format!("{}{thread}, {}", self.place_name(&m.channel_id), date(m.at));
                let label = format!("{name}, {about}: {}", m.text);
                let row = base.child(side(face)).child(
                    div()
                        .flex_1()
                        .min_w_0()
                        .child(
                            div()
                                .flex()
                                .flex_wrap()
                                .justify_between()
                                .gap_x_3()
                                .child(div().font_weight(FontWeight::SEMIBOLD).child(name))
                                .child(soft(about)),
                        )
                        .child(div().line_clamp(3).child(with_marks(&m.text, words))),
                );
                (label, row)
            }
        }
    }

    pub(super) fn search_panel(&self, cx: &mut Context<Self>) -> Option<AnyElement> {
        let s = self.searching.as_ref()?;
        let typed = s.input.read(cx).value();
        let searched = !typed.trim().is_empty();
        let mut n = 0;
        let mut rows: Vec<AnyElement> = vec![];
        for row in self.found(cx) {
            if let Row::Title(title) = row {
                rows.push(
                    div()
                        .px_3()
                        .pt_3()
                        .pb_1()
                        .text_size(px(13.))
                        .font_weight(FontWeight::MEDIUM)
                        .text_color(rgb(SOFT))
                        .child(title)
                        .into_any_element(),
                );
                continue;
            }
            let at = n;
            n += 1;
            let (label, row) = self.result(&row, &s.words);
            rows.push(
                row.id(("result", at))
                    .role(Aria::ListBoxOption)
                    .aria_label(label)
                    .aria_selected(at == s.at)
                    .flex_shrink_0()
                    .rounded(px(10.))
                    .when(at == s.at, |d| d.bg(rgb(NEST)))
                    .hover(|s| s.bg(rgb(NEST)))
                    .on_click(cx.listener(move |this, _, window, cx| {
                        this.open_result(Some(at), window, cx)
                    }))
                    .into_any_element(),
            );
        }
        let nothing =
            searched && s.done && !s.loading && s.messages.is_empty() && s.files.is_empty();
        let older = s
            .more
            .then(|| s.messages.last().map(|m| m.cursor))
            .flatten();
        let here = self.open.as_ref().filter(|_| searched).map(|id| {
            Checkbox::new("here")
                .label(format!("Only in {}", self.place_name(id)))
                .checked(s.here)
                .on_click(cx.listener(|this, on: &bool, _, cx| {
                    if let Some(s) = &mut this.searching {
                        s.here = *on;
                    }
                    this.typed(Duration::ZERO, cx);
                }))
        });
        let panel = div()
            .id("search")
            .role(Aria::Dialog)
            .aria_label("Search or jump to")
            .occlude()
            .w(px(660.))
            .max_w_full()
            .max_h_full()
            .flex()
            .flex_col()
            .rounded(px(18.))
            .border_1()
            .border_color(rgb(LINE))
            .bg(rgb(RAISED))
            .shadow_lg()
            .on_mouse_down(MouseButton::Left, |_, _, cx| cx.stop_propagation())
            .capture_action(cx.listener(|this, _: &input::MoveUp, _, cx| {
                cx.stop_propagation();
                this.step(-1, cx);
            }))
            .capture_action(cx.listener(|this, _: &input::MoveDown, _, cx| {
                cx.stop_propagation();
                this.step(1, cx);
            }))
            .capture_action(cx.listener(|this, _: &input::Escape, window, cx| {
                cx.stop_propagation();
                this.stop_searching(window, cx);
            }))
            .child(
                div()
                    .p_3()
                    .flex()
                    .flex_col()
                    .gap_2()
                    .border_b_1()
                    .border_color(rgb(LINE))
                    .child(
                        Input::new(&s.input)
                            .aria_label("Search messages and files")
                            .with_size(Size::Large),
                    )
                    .children(here),
            )
            .child(
                div()
                    .id("results")
                    .flex_1()
                    .min_h_0()
                    .overflow_y_scroll()
                    .track_scroll(&s.scroll)
                    .px_2()
                    .pb_2()
                    .children(rows)
                    .children(s.problem.clone().map(|p| {
                        div().p_3().child(look::problem(p))
                    }))
                    .when(nothing, |d| {
                        d.child(div().p_3().text_color(rgb(SOFT)).child(
                            "No message or file has all of those words. Try fewer, or part of a word.",
                        ))
                    })
                    .children(older.map(|cursor| {
                        div().p_2().child(
                            Button::new("older")
                                .outline()
                                .small()
                                .label("Show older")
                                .loading(s.loading)
                                .on_click(cx.listener(move |this, _, _, cx| {
                                    if this.searching.as_ref().is_some_and(|s| !s.loading) {
                                        this.find(Some(cursor), cx);
                                    }
                                })),
                        )
                    })),
            );
        Some(
            div()
                .id("behind-search")
                .occlude()
                .absolute()
                .inset_0()
                .flex()
                .items_start()
                .justify_center()
                .px_4()
                .pt(px(70.))
                .pb_6()
                .bg(rgb(VOID).opacity(0.65))
                .on_mouse_down(
                    MouseButton::Left,
                    cx.listener(|this, _, window, cx| this.stop_searching(window, cx)),
                )
                .child(panel)
                .into_any_element(),
        )
    }
}

#[cfg(test)]
mod tests {
    use super::{Goal, Jump, best, marked};

    #[test]
    fn the_closest_name_comes_first() {
        let jump = |name: &str, about: &str| Jump {
            goal: Goal::Chat(name.into()),
            name: name.to_string().into(),
            about: about.to_string().into(),
        };
        let all = vec![
            jump("random", "design and more"),
            jump("web-design", ""),
            jump("Design", ""),
            jump("general", ""),
        ];
        let names = |words| {
            let found = best(all.clone(), words);
            found.iter().map(|j| j.name.to_string()).collect::<Vec<_>>()
        };
        assert_eq!(names("des"), ["Design", "web-design", "random"]);
        assert_eq!(names("").len(), 4);
        assert!(names("x").is_empty());
    }

    #[test]
    fn marks_every_word() {
        assert_eq!(
            marked("Price of a PRICE list", "price list"),
            [0..5, 11..16, 17..21]
        );
        let one = |text, words| {
            let found = marked(text, words);
            assert_eq!(found.len(), 1);
            text[found[0].clone()].to_string()
        };
        assert_eq!(one("pricing", "pri pricing"), "pricing");
        assert_eq!(one("कीमत क्या है", "क्या"), "क्या");
        assert!(marked("nothing", "").is_empty());
    }
}
