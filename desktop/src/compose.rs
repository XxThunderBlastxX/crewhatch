//! The box for writing a message: its text, the people tagged in it, and the
//! files that go with it. Each chat and thread keeps its own, so what someone
//! started to write stays there.
use crate::files;
use crate::look::{self, *};
use crate::server::{Refused, Server};
use crate::types::{FileInfo, Role};
use gpui_kit::assets::IconName as Icons;
use gpui_kit::component::button::{Button, ButtonVariants};
use gpui_kit::component::input::{
    self, InlineToken, InputContent, InputEvent, Textarea, TextareaState,
};
use gpui_kit::component::spinner::Spinner;
use gpui_kit::component::{Disableable, Icon, Sizable};
use gpui_kit::prelude::*;
use gpui_kit::{Role as Aria, *};
use std::ops::Range;
use std::path::PathBuf;

pub enum Said {
    Send {
        body: String,
        files: Vec<FileInfo>,
    },
    /// The server ended the sign-in.
    SignedOut,
}

/// Someone who can be tagged.
#[derive(Clone, PartialEq)]
pub struct Name {
    pub id: String,
    /// What follows the @.
    pub label: SharedString,
    pub title: SharedString,
    /// What an AI teammate does. People have none.
    pub role: Option<Role>,
}

enum Upload {
    Going(#[allow(dead_code, reason = "dropping it stops waiting")] Task<()>),
    Ready(FileInfo),
    Failed(SharedString),
}

struct Attached {
    key: usize,
    name: SharedString,
    state: Upload,
}

struct Picking {
    /// Where the @ is.
    from: usize,
    found: Vec<Name>,
    at: usize,
}

pub struct Composer {
    server: Server,
    channel: String,
    hint: SharedString,
    names: Vec<Name>,
    input: Entity<TextareaState>,
    picking: Option<Picking>,
    files: Vec<Attached>,
    uploads: usize,
    problem: Option<SharedString>,
    _watch: Subscription,
}

impl EventEmitter<Said> for Composer {}

impl Composer {
    pub fn new(
        server: Server,
        channel: String,
        hint: SharedString,
        names: Vec<Name>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Self {
        let input = cx.new(|cx| {
            TextareaState::new(window, cx)
                .auto_grow(1, 8)
                .submit_on_enter(true)
                .placeholder(hint.clone())
        });
        let watch =
            cx.subscribe_in(
                &input,
                window,
                |this, _, event: &InputEvent, window, cx| match event {
                    InputEvent::Change => this.changed(cx),
                    InputEvent::PressEnter { shift: false, .. } if !this.pick(window, cx) => {
                        this.send(window, cx)
                    }
                    // Clicking somewhere in the list keeps the box focused.
                    InputEvent::Blur => {
                        this.picking = None;
                        cx.notify();
                    }
                    _ => {}
                },
            );
        Self {
            server,
            channel,
            hint,
            names,
            input,
            picking: None,
            files: vec![],
            uploads: 0,
            problem: None,
            _watch: watch,
        }
    }

    pub fn focus(&self, window: &mut Window, cx: &mut Context<Self>) {
        self.input.update(cx, |i, cx| i.focus(window, cx));
    }

    /// The team or the chat changed.
    pub fn set_names(&mut self, names: Vec<Name>, cx: &mut Context<Self>) {
        if self.names != names {
            self.names = names;
            cx.notify();
        }
    }

    fn changed(&mut self, cx: &mut Context<Self>) {
        self.problem = None;
        let (text, cursor) = {
            let i = self.input.read(cx);
            (i.value(), i.cursor())
        };
        // Names are marked wherever they are, so a pasted one counts too.
        let labels: Vec<_> = self.names.iter().map(|n| n.label.as_ref()).collect();
        let content = {
            let old = self.input.read(cx).tokens();
            let mut content = InputContent::new(text.clone());
            for (range, who) in mentions(&text, &labels) {
                // Someone may still be typing a longer name.
                if range.end == cursor && !old.iter().any(|t| t.range() == range) {
                    continue;
                }
                let token =
                    InlineToken::new(self.names[who].id.clone(), text[range.clone()].to_string());
                if let Ok(more) = content.clone().with_token(range, token) {
                    content = more;
                }
            }
            content
        };
        // Refused while a word is being composed. The next change tries again.
        let _ = self.input.update(cx, |i, cx| i.set_tokens(content, cx));
        let marked = self.input.read(cx).tokens();
        self.picking = typing(&text, cursor)
            .filter(|from| !marked.iter().any(|t| t.range().contains(from)))
            .and_then(|from| {
                let found = matching(&self.names, &text[from + 1..cursor]);
                (!found.is_empty()).then_some(Picking { from, found, at: 0 })
            });
        cx.notify();
    }

    /// Puts in the chosen name. Says whether there was one to choose.
    fn pick(&mut self, window: &mut Window, cx: &mut Context<Self>) -> bool {
        let Some(p) = self.picking.take() else {
            return false;
        };
        let name = &p.found[p.at];
        self.input.update(cx, |i, cx| {
            let token = InlineToken::new(name.id.clone(), format!("@{}", name.label));
            let to = i.cursor();
            if i.replace_range_with_token(p.from..to, token, window, cx)
                .is_ok()
            {
                i.insert(" ", window, cx);
            }
            i.focus(window, cx);
        });
        cx.notify();
        true
    }

    fn step(&mut self, by: isize, cx: &mut Context<Self>) -> bool {
        let Some(p) = &mut self.picking else {
            return false;
        };
        p.at = (p.at as isize + by).rem_euclid(p.found.len() as isize) as usize;
        cx.notify();
        true
    }

    /// Starts a tag, for those who don't know the @.
    fn tag(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.input.update(cx, |i, cx| {
            let glued = i.value()[..i.cursor()]
                .chars()
                .next_back()
                .is_some_and(|c| !c.is_whitespace());
            i.insert(if glued { " @" } else { "@" }, window, cx);
            i.focus(window, cx);
        });
    }

    fn uploading(&self) -> bool {
        let mut files = self.files.iter();
        files.any(|f| matches!(f.state, Upload::Going(_)))
    }

    fn can_send(&self, cx: &App) -> bool {
        let ready = self
            .files
            .iter()
            .any(|f| matches!(f.state, Upload::Ready(_)));
        !self.uploading() && (ready || !self.input.read(cx).value().trim().is_empty())
    }

    fn send(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if !self.can_send(cx) {
            return;
        }
        let body = self.input.read(cx).value().trim().to_string();
        let mut files = vec![];
        // One that failed stays, so nobody thinks it was sent.
        self.files.retain(|f| match &f.state {
            Upload::Ready(file) => {
                files.push(file.clone());
                false
            }
            _ => true,
        });
        self.picking = None;
        self.input.update(cx, |i, cx| {
            i.set_value(InputContent::new(""), window, cx);
            i.focus(window, cx);
        });
        cx.emit(Said::Send { body, files });
        cx.notify();
    }

    pub fn add_paths(&mut self, paths: &[PathBuf], cx: &mut Context<Self>) {
        for path in paths {
            let name = path
                .file_name()
                .map_or("file".into(), |n| n.to_string_lossy().into_owned());
            let path = path.clone();
            let read = cx.background_spawn(async move { files::read(&path) });
            self.add(name, read, cx);
        }
    }

    /// Files go up right away, so sending is quick. The server removes one
    /// that is never sent after a day.
    fn add(&mut self, name: String, read: Task<Result<Vec<u8>, String>>, cx: &mut Context<Self>) {
        cx.notify();
        if self.files.len() >= files::MOST_FILES {
            self.problem = Some("A message can have up to 10 files.".into());
            return;
        }
        self.uploads += 1;
        let key = self.uploads;
        let (server, channel, called) = (self.server.clone(), self.channel.clone(), name.clone());
        let task = cx.spawn(async move |this, cx| {
            let done = match read.await {
                Ok(bytes) => server.upload(&channel, &called, bytes).await,
                Err(message) => Err(Refused { status: 0, message }),
            };
            let _ = this.update(cx, |this, cx| {
                let Some(f) = this.files.iter_mut().find(|f| f.key == key) else {
                    return;
                };
                f.state = match done {
                    Ok(file) => Upload::Ready(file),
                    Err(e) => {
                        if e.status == 401 {
                            cx.emit(Said::SignedOut);
                        }
                        Upload::Failed(e.message.into())
                    }
                };
                cx.notify();
            });
        });
        self.files.push(Attached {
            key,
            name: name.into(),
            state: Upload::Going(task),
        });
    }

    fn remove(&mut self, key: usize, cx: &mut Context<Self>) {
        let Some(at) = self.files.iter().position(|f| f.key == key) else {
            return;
        };
        self.problem = None;
        if let Upload::Ready(file) = self.files.remove(at).state {
            let server = self.server.clone();
            cx.spawn(async move |_, _| {
                let _ = server.delete(&format!("/files/{}", file.id)).await;
            })
            .detach();
        }
        cx.notify();
    }

    fn choose(&mut self, cx: &mut Context<Self>) {
        let chosen = cx.prompt_for_paths(PathPromptOptions {
            files: true,
            directories: false,
            multiple: true,
            prompt: Some("Attach".into()),
        });
        cx.spawn(async move |this, cx| {
            if let Ok(Ok(Some(paths))) = chosen.await {
                let _ = this.update(cx, |this, cx| this.add_paths(&paths, cx));
            }
        })
        .detach();
    }

    /// Takes copied files and pictures. Copied spreadsheet cells come as text
    /// and a picture of them, and then the text is meant.
    fn paste(&mut self, item: &ClipboardItem, cx: &mut Context<Self>) -> bool {
        let mut pictures = vec![];
        let mut text = false;
        for entry in item.entries() {
            match entry {
                ClipboardEntry::ExternalPaths(paths) if !paths.paths().is_empty() => {
                    self.add_paths(paths.paths(), cx);
                    return true;
                }
                ClipboardEntry::Image(image) => pictures.push(image.clone()),
                ClipboardEntry::String(s) => text |= !s.text().is_empty(),
                _ => {}
            }
        }
        if text || pictures.is_empty() {
            return false;
        }
        for image in pictures {
            // Making the file can take a moment, so the name comes first.
            let end = match image.format {
                ImageFormat::Jpeg => "jpg",
                ImageFormat::Webp => "webp",
                ImageFormat::Gif => "gif",
                _ => "png",
            };
            let read = cx.background_spawn(async move {
                let bytes = files::copied(&image).ok_or("This picture can't be pasted.")?;
                if bytes.len() as u64 > files::MOST_BYTES {
                    return Err(files::TOO_LARGE.into());
                }
                Ok(bytes)
            });
            self.add(format!("Pasted picture.{end}"), read, cx);
        }
        true
    }

    fn picker(&self, p: &Picking, cx: &mut Context<Self>) -> impl IntoElement {
        div()
            .id("tag-list")
            .role(Aria::ListBox)
            .aria_label("Tag a teammate")
            .occlude()
            .absolute()
            .bottom_full()
            .left_0()
            .mb_1()
            .w(px(290.))
            .p_1()
            .rounded(px(14.))
            .bg(rgb(RAISED))
            .border_1()
            .border_color(rgb(LINE))
            .shadow_lg()
            .children(p.found.iter().enumerate().map(|(i, n)| {
                let face = match &n.role {
                    Some(role) => look::bot(Some(role), Mood::Idle, 26.).into_any_element(),
                    None => look::person(&n.label, 24.).into_any_element(),
                };
                div()
                    .id(("tag", i))
                    .role(Aria::ListBoxOption)
                    .aria_label(n.label.clone())
                    .aria_selected(i == p.at)
                    .flex()
                    .items_center()
                    .gap_2()
                    .px_2()
                    .py_1()
                    .rounded(px(10.))
                    .when(i == p.at, |d| d.bg(rgb(NEST)))
                    .hover(|s| s.bg(rgb(NEST)))
                    .child(face)
                    .child(div().flex_shrink_0().child(n.label.clone()))
                    .child(
                        div()
                            .min_w_0()
                            .truncate()
                            .text_sm()
                            .text_color(rgb(SOFT))
                            .child(n.title.clone()),
                    )
                    // Before the click ends, so the box doesn't lose the focus.
                    .on_mouse_down(
                        MouseButton::Left,
                        cx.listener(move |this, _, window, cx| {
                            cx.stop_propagation();
                            window.prevent_default();
                            if let Some(p) = &mut this.picking {
                                p.at = i;
                            }
                            this.pick(window, cx);
                        }),
                    )
            }))
    }

    fn attached(&self, f: &Attached, cx: &mut Context<Self>) -> Div {
        let key = f.key;
        let (icon, note) = match &f.state {
            Upload::Going(_) => (Spinner::new().small().into_any_element(), None),
            state => (
                Icon::new(Icons::File)
                    .size(px(15.))
                    .text_color(rgb(SOFT))
                    .into_any_element(),
                match state {
                    Upload::Failed(why) => Some(why.clone()),
                    _ => None,
                },
            ),
        };
        div()
            .flex()
            .items_center()
            .gap_2()
            .max_w_full()
            .pl_2()
            .pr_1()
            .py_0p5()
            .rounded(px(10.))
            .bg(rgb(NEST))
            .text_sm()
            .child(icon)
            .child(div().min_w_0().truncate().child(f.name.clone()))
            .children(note.map(|n| look::problem(n).flex_shrink_0()))
            .child(
                Button::new(("remove", key))
                    .ghost()
                    .xsmall()
                    .icon(Icons::X)
                    .accessibility_label(format!("Remove {}", f.name))
                    .on_click(cx.listener(move |this, _, _, cx| this.remove(key, cx))),
            )
    }
}

impl Render for Composer {
    fn render(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let me = cx.entity();
        let ready = self.can_send(cx);
        div()
            .relative()
            .mx_4()
            .mb_4()
            .mt_1()
            .p_1p5()
            .rounded(px(16.))
            .border_1()
            .border_color(rgb(LINE))
            .bg(rgb(RAISED))
            // The list of names takes these keys while it is open.
            .capture_action(cx.listener(|this, _: &input::MoveUp, _, cx| {
                if this.step(-1, cx) {
                    cx.stop_propagation();
                }
            }))
            .capture_action(cx.listener(|this, _: &input::MoveDown, _, cx| {
                if this.step(1, cx) {
                    cx.stop_propagation();
                }
            }))
            .capture_action(cx.listener(|this, _: &input::Escape, _, cx| {
                if this.picking.take().is_some() {
                    cx.stop_propagation();
                    cx.notify();
                }
            }))
            // Otherwise Tab goes on to the buttons, as everywhere else.
            .capture_action(cx.listener(|this, _: &input::IndentInline, window, cx| {
                cx.stop_propagation();
                if !this.pick(window, cx) {
                    window.focus_next(cx);
                }
            }))
            .capture_action(cx.listener(|_, _: &input::OutdentInline, window, cx| {
                cx.stop_propagation();
                window.focus_prev(cx);
            }))
            .children(self.picking.as_ref().map(|p| self.picker(p, cx)))
            .when(!self.files.is_empty(), |d| {
                d.child(
                    div()
                        .flex()
                        .flex_wrap()
                        .gap_1p5()
                        .p_1()
                        .children(self.files.iter().map(|f| self.attached(f, cx))),
                )
            })
            .children(
                self.problem
                    .clone()
                    .map(|p| div().px_2().py_1().text_sm().child(look::problem(p))),
            )
            .child(
                div()
                    .flex()
                    .items_end()
                    .gap_0p5()
                    .child(
                        div().flex_1().min_w_0().child(
                            Textarea::new(&self.input)
                                .appearance(false)
                                .text_size(px(15.))
                                .aria_label(self.hint.clone())
                                .on_paste(move |item, _, cx| {
                                    me.update(cx, |this, cx| this.paste(item, cx))
                                }),
                        ),
                    )
                    .child(
                        Button::new("tag")
                            .ghost()
                            .icon(Icons::AtSign)
                            .tooltip("Tag a teammate")
                            .accessibility_label("Tag a teammate")
                            .on_click(cx.listener(|this, _, window, cx| this.tag(window, cx))),
                    )
                    .child(
                        Button::new("attach")
                            .ghost()
                            .icon(Icons::Paperclip)
                            .tooltip("Attach files")
                            .accessibility_label("Attach files")
                            .on_click(cx.listener(|this, _, _, cx| this.choose(cx))),
                    )
                    .child(
                        Button::new("send")
                            .primary()
                            .icon(Icons::ArrowUp)
                            .tooltip("Send")
                            .accessibility_label("Send")
                            .disabled(!ready)
                            .on_click(cx.listener(|this, _, window, cx| this.send(window, cx))),
                    ),
            )
    }
}

/// Where the @ of the name being typed is. A tag only starts after a space or
/// a mark, so an email address isn't one.
fn typing(text: &str, cursor: usize) -> Option<usize> {
    let before = &text[..cursor];
    let from = before.rfind('@')?;
    let glued = before[..from]
        .chars()
        .next_back()
        .is_some_and(char::is_alphanumeric);
    (!glued && !before[from..].contains(char::is_whitespace)).then_some(from)
}

fn matching(names: &[Name], typed: &str) -> Vec<Name> {
    let typed = typed.to_lowercase();
    let has = |s: &SharedString| s.to_lowercase().contains(&typed);
    let found = names.iter().filter(|n| has(&n.label) || has(&n.title));
    found.take(8).cloned().collect()
}

/// Every whole name after an @, and which of the labels it is.
fn mentions(text: &str, labels: &[&str]) -> Vec<(Range<usize>, usize)> {
    let mut found: Vec<(Range<usize>, usize)> = vec![];
    for (at, _) in text.match_indices('@') {
        let before = text[..at].chars().next_back();
        if before.is_some_and(char::is_alphanumeric)
            || found.last().is_some_and(|(r, _)| r.end > at)
        {
            continue;
        }
        let rest = &text[at + 1..];
        let best = labels
            .iter()
            .enumerate()
            .filter_map(|(i, l)| Some((starts_with(rest, l)?, i)))
            .filter(|(n, _)| {
                let next = rest[*n..].chars().next();
                !next.is_some_and(|c| c.is_alphanumeric() || c == '_')
            })
            .max_by_key(|(n, _)| *n);
        if let Some((n, who)) = best {
            found.push((at..at + 1 + n, who));
        }
    }
    found
}

/// How much of the text the label takes, whether or not letters are large.
pub fn starts_with(text: &str, label: &str) -> Option<usize> {
    let mut rest = text.chars();
    for l in label.chars() {
        if !rest.next()?.to_lowercase().eq(l.to_lowercase()) {
            return None;
        }
    }
    (!label.is_empty()).then(|| text.len() - rest.as_str().len())
}

#[cfg(test)]
mod tests {
    // Not everything from above, because GPUI brings its own #[test].
    use super::{Name, matching, mentions, typing};

    #[test]
    fn finds_whole_names() {
        let labels = ["CTO", "Ravi", "Ravi Kumar", "आशा"];
        let found = |text: &str| -> Vec<String> {
            mentions(text, &labels)
                .into_iter()
                .map(|(r, who)| format!("{}={}", &text[r], labels[who]))
                .collect()
        };
        assert_eq!(found("@cto and @Ravi, hi"), ["@cto=CTO", "@Ravi=Ravi"]);
        assert_eq!(found("@ravi kumar!"), ["@ravi kumar=Ravi Kumar"]);
        assert_eq!(found("(@CTO)@CTO"), ["@CTO=CTO", "@CTO=CTO"]);
        assert_eq!(found("नमस्ते @आशा।"), ["@आशा=आशा"]);
        for none in ["me@cto", "@ctos", "@", "@@", "@nobody", "cto"] {
            assert!(found(none).is_empty(), "{none}");
        }
    }

    #[test]
    fn notices_a_name_being_typed() {
        assert_eq!(typing("hi @en", 6), Some(3));
        assert_eq!(typing("@", 1), Some(0));
        assert_eq!(typing("hi @en there", 6), Some(3));
        assert_eq!(typing("hi @en there", 12), None);
        assert_eq!(typing("me@example", 10), None);
        assert_eq!(typing("hi", 2), None);
    }

    #[test]
    fn looks_for_names_and_titles() {
        let name = |label: &str, title: &str| Name {
            id: label.into(),
            label: label.to_string().into(),
            title: title.to_string().into(),
            role: None,
        };
        let names = [name("CTO", "Technology"), name("Ravi", "")];
        let found = |typed| {
            let found = matching(&names, typed);
            found.iter().map(|n| n.id.clone()).collect::<Vec<_>>()
        };
        assert_eq!(found(""), ["CTO", "Ravi"]);
        assert_eq!(found("AV"), ["Ravi"]);
        assert_eq!(found("tech"), ["CTO"]);
        assert!(found("x").is_empty());
    }
}
