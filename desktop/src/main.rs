//! A trial, not the desktop app. It checks the three things that could rule
//! GPUI out before any real screens are built: a long channel that scrolls while
//! a teammate writes, the message box, and opening on every system.
//!
//!   cargo run --release                         open the trial channel
//!   TRIAL=hindi cargo run --release --features drive   compose a Hindi word
//!   TRIAL=scroll cargo run --release            measure scrolling, then quit
use gpui_kit::InputEvent as _;
use gpui_kit::component::avatar::Avatar;
use gpui_kit::component::input::{InlineToken, InputContent, InputEvent, Textarea, TextareaState};
use gpui_kit::component::message_scroller::{MessageScroller, MessageScrollerState};
use gpui_kit::component::text::TextView;
use gpui_kit::component::{Theme, ThemeMode};
use gpui_kit::prelude::*;
use gpui_kit::*;
use std::time::{Duration, Instant};

const COUNT: usize = 10_000;
const PEOPLE: [(&str, u32); 6] = [
    ("Asha", 0xa0a0a8),
    ("Engineer", 0x6fb1ff),
    ("Designer", 0xff9ecb),
    ("Marketer", 0xffc53d),
    ("Ravi", 0xa0a0a8),
    ("HR", 0x5bd68f),
];

struct Row {
    who: usize,
    body: SharedString,
}

/// Rows of very different heights, because equal ones would be an easy test.
fn history() -> Vec<Row> {
    (0..COUNT)
        .map(|i| {
            let body = match i % 8 {
                0 => format!("Message {i}. Can someone look at the signup page?"),
                1 => format!("Message {i}. The name isn't trimmed, so **two accounts** can look the same. I'd fix it in `signup.go` and add a test.\n\n- trim the name\n- refuse an empty one\n- say why in plain words"),
                2 => format!("Message {i}. नमस्ते, क्या आप कल की रिपोर्ट भेज सकते हैं? ग्राहकों ने कीमत के बारे में पूछा है।"),
                3 => format!("Message {i}.\n\n```rust\nfn greet(name: &str) -> String {{\n    format!(\"Hello {{}}\", name.trim())\n}}\n```"),
                4 => "Done.".into(),
                5 => format!("Message {i}.\n\n| Company | Price | Source |\n|---|---|---|\n| Northwind | $29 a month | northwind.example |\n| Fabrikam | $99 a month | fabrikam.example |"),
                6 => format!("Message {i}. {}", "A longer note that wraps over several lines so rows differ in height. ".repeat(6)),
                _ => format!("Message {i}. Thanks, that works 🎉 See [the plan](https://example.com)."),
            };
            Row { who: i % PEOPLE.len(), body: body.into() }
        })
        .collect()
}

const WRITING: &str = "Working through it now. I read the **signup code** first, then the tests. The name is saved as typed, so spaces stay on both ends. ";

struct Trial {
    rows: Vec<Row>,
    list: Entity<MessageScrollerState>,
    input: Entity<TextareaState>,
    /// Where the "@" being typed starts, and the names that match it.
    picking: Option<(usize, Vec<&'static str>)>,
    _keep: Vec<Subscription>,
}

impl Trial {
    fn new(window: &mut Window, cx: &mut Context<Self>) -> Self {
        let rows = history();
        let list = cx.new(|cx| MessageScrollerState::new(rows.len(), cx));
        let input = cx.new(|cx| {
            TextareaState::new(window, cx)
                .auto_grow(1, 8)
                .submit_on_enter(true)
                .placeholder("Message #general")
        });
        let watch = cx.subscribe_in(
            &input,
            window,
            |this, input, event: &InputEvent, window, cx| match event {
                InputEvent::Change => this.look_for_mention(cx),
                InputEvent::PressEnter { shift: false, .. } => {
                    if let Some(name) = this.picking.as_ref().and_then(|p| p.1.first().copied()) {
                        return this.mention(name, window, cx);
                    }
                    let (body, tags) = {
                        let i = input.read(cx);
                        (
                            i.value(),
                            i.tokens()
                                .iter()
                                .map(|t| t.token().id().to_string())
                                .collect::<Vec<_>>(),
                        )
                    };
                    if body.trim().is_empty() {
                        return;
                    }
                    println!("sent {body:?} tags {tags:?}");
                    this.push(Row { who: 0, body }, cx);
                    input.update(cx, |i, cx| i.set_value(InputContent::new(""), window, cx));
                }
                _ => {}
            },
        );
        input.update(cx, |i, cx| i.focus(window, cx));
        // A teammate that never stops writing, a word at a time.
        cx.spawn(async move |this, cx| {
            let words: Vec<&str> = WRITING.split_inclusive(' ').collect();
            let mut n = 0;
            loop {
                cx.background_executor()
                    .timer(Duration::from_millis(25))
                    .await;
                let word = words[n % words.len()];
                n += 1;
                let fresh = n % 400 == 1;
                if this
                    .update(cx, |this, cx| this.write(word, fresh, cx))
                    .is_err()
                {
                    return;
                }
            }
        })
        .detach();
        Self {
            rows,
            list,
            input,
            picking: None,
            _keep: vec![watch],
        }
    }

    fn push(&mut self, row: Row, cx: &mut Context<Self>) {
        self.rows.push(row);
        self.list.update(cx, |l, cx| l.append(1, cx));
        cx.notify();
    }

    fn write(&mut self, word: &str, fresh: bool, cx: &mut Context<Self>) {
        if fresh {
            return self.push(
                Row {
                    who: 1,
                    body: word.to_string().into(),
                },
                cx,
            );
        }
        let Some(at) = self.rows.iter().rposition(|r| r.who == 1) else {
            return;
        };
        self.rows[at].body = format!("{}{word}", self.rows[at].body).into();
        self.list
            .update(cx, |l, cx| l.remeasure_items(at..at + 1, cx));
        cx.notify();
    }

    fn look_for_mention(&mut self, cx: &mut Context<Self>) {
        let input = self.input.read(cx);
        let (text, end) = (input.value(), input.cursor());
        self.picking = text[..end].rfind('@').and_then(|at| {
            let typed = &text[at + 1..end];
            let inside = input.tokens().iter().any(|t| t.range().contains(&at));
            let found: Vec<_> = PEOPLE
                .iter()
                .map(|p| p.0)
                .filter(|n| n.to_lowercase().starts_with(&typed.to_lowercase()))
                .collect();
            (!inside && !typed.contains(char::is_whitespace) && !found.is_empty())
                .then_some((at, found))
        });
        cx.notify();
    }

    fn mention(&mut self, name: &'static str, window: &mut Window, cx: &mut Context<Self>) {
        let Some((at, _)) = self.picking.take() else {
            return;
        };
        self.input.update(cx, |i, cx| {
            let end = i.cursor();
            match i.replace_range_with_token(
                at..end,
                InlineToken::new(name, format!("@{name}")),
                window,
                cx,
            ) {
                Ok(()) => i.insert(" ", window, cx),
                Err(e) => println!("mention refused: {e}"),
            }
        });
        cx.notify();
    }
}

impl Render for Trial {
    fn render(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let me = cx.entity();
        let picker = self.picking.as_ref().map(|(_, names)| {
            div()
                .absolute()
                .bottom(px(64.))
                .left(px(20.))
                .w(px(220.))
                .p_1()
                .rounded(px(12.))
                .bg(rgb(0x161618))
                .border_1()
                .border_color(rgb(0x242427))
                .children(names.iter().enumerate().map(|(i, name)| {
                    let name = *name;
                    div()
                        .id(name)
                        .px_2()
                        .py_1()
                        .rounded(px(8.))
                        .when(i == 0, |d| d.bg(rgb(0x212124)))
                        .child(name)
                        .on_click(
                            cx.listener(move |this, _, window, cx| this.mention(name, window, cx)),
                        )
                }))
        });
        div()
            .size_full()
            .flex()
            .flex_col()
            .bg(rgb(0x000000))
            .text_color(rgb(0xf5f5f6))
            .text_size(px(15.))
            .child(
                div()
                    .px_5()
                    .py_3()
                    .border_b_1()
                    .border_color(rgb(0x242427))
                    .font_weight(FontWeight::SEMIBOLD)
                    .child("# general"),
            )
            .child(div().flex_1().min_h_0().child(MessageScroller::new(
                "messages",
                self.list.clone(),
                move |i, _, cx| {
                    let row = &me.read(cx).rows[i];
                    let (name, colour) = PEOPLE[row.who];
                    div()
                        .flex()
                        .gap_3()
                        .px_5()
                        .py_2()
                        .child(Avatar::new().name(name))
                        .child(
                            div()
                                .flex_1()
                                .min_w_0()
                                .child(
                                    div()
                                        .font_weight(FontWeight::SEMIBOLD)
                                        .text_color(rgb(colour))
                                        .child(name),
                                )
                                .child(
                                    TextView::markdown(("body", i), row.body.clone())
                                        .selectable(true),
                                ),
                        )
                },
            )))
            .child(
                div()
                    .p_3()
                    .child(Textarea::new(&self.input).aria_label("Message")),
            )
            .children(picker)
    }
}

/// Types a Hindi word the way an input method does: it stays underlined and
/// changes with every key, and only the last step puts it in for good.
#[cfg(feature = "drive")]
fn compose(input: Entity<TextareaState>, window: &mut Window, cx: &mut App) {
    window
        .spawn(cx, async move |cx| {
            for (i, text) in ["न", "नम", "नमस", "नमस्", "नमस्त", "नमस्ते"]
                .into_iter()
                .enumerate()
            {
                cx.background_executor()
                    .timer(Duration::from_millis(if i == 0 { 1500 } else { 150 }))
                    .await;
                let _ = cx.update(|window, cx| {
                    let end = text.encode_utf16().count();
                    let handler =
                        ElementInputHandler::new(input.read(cx).input_bounds(), input.clone());
                    let mut ime = gpui_kit::test::TestInput::new(handler, window);
                    ime.compose_text(None, text, Some(end..end), cx);
                    println!("composing {text} marked {:?}", ime.marked_text_range(cx));
                });
            }
            cx.background_executor()
                .timer(Duration::from_millis(2000))
                .await;
            let _ = cx.update(|window, cx| {
                let handler =
                    ElementInputHandler::new(input.read(cx).input_bounds(), input.clone());
                let mut ime = gpui_kit::test::TestInput::new(handler, window);
                ime.commit_text("नमस्ते", cx);
                println!(
                    "committed {:?} marked {:?}",
                    input.read(cx).value(),
                    ime.marked_text_range(cx)
                );
            });
        })
        .detach();
}

/// Sends a wheel event every frame, the way a trackpad does, and reports how
/// long each frame took. It goes up for a while, then jumps through the history.
struct Probe {
    from: Instant,
    last: Option<Instant>,
    gaps: Vec<f64>,
    seconds: u64,
}

fn probe(mut p: Probe, list: Entity<MessageScrollerState>, window: &mut Window, cx: &mut App) {
    let now = Instant::now();
    if let Some(last) = p.last.replace(now) {
        p.gaps.push((now - last).as_secs_f64() * 1000.);
    }
    let gone = p.from.elapsed().as_secs();
    if gone >= p.seconds {
        report(p, window);
        return cx.quit();
    }
    // Every fifth second starts somewhere else in the history.
    if p.gaps.len() % 600 == 599 {
        let at = (p.gaps.len() * 7919) % COUNT;
        list.update(cx, |l, cx| l.scroll_to_item(at, cx));
    }
    let down = gone % 4 >= 2;
    let size = window.viewport_size();
    window.dispatch_event(
        ScrollEvent {
            position: point(size.width / 2., size.height / 2.),
            delta: ScrollDelta::Pixels(point(px(0.), px(if down { -90. } else { 90. }))),
            ..Default::default()
        }
        .to_platform_input(),
        cx,
    );
    window.refresh();
    window.on_next_frame(move |window, cx| probe(p, list, window, cx));
}

fn report(mut p: Probe, window: &Window) {
    // When the long pauses came, to tell a slow start from a slow middle.
    let mut at_ms = 0.;
    for gap in &p.gaps {
        at_ms += gap;
        if *gap > 50. {
            println!("paused {gap:.0} ms, {:.1} s in", at_ms / 1000.);
        }
    }
    p.gaps.sort_by(f64::total_cmp);
    let at = |q: f64| p.gaps[((p.gaps.len() - 1) as f64 * q) as usize];
    let over = |ms: f64| p.gaps.iter().filter(|g| **g > ms).count();
    println!(
        "frames {} in {}s, about {:.0} a second",
        p.gaps.len(),
        p.seconds,
        p.gaps.len() as f64 / p.seconds as f64
    );
    println!(
        "between frames: half under {:.1} ms, 99% under {:.1} ms, worst {:.1} ms",
        at(0.5),
        at(0.99),
        at(1.)
    );
    println!(
        "over 16.7 ms: {}, over 33 ms: {}, over 100 ms: {}",
        over(16.7),
        over(33.),
        over(100.)
    );
    let d = window.frame_duration_snapshot().draw_duration_histogram;
    let ms = |n: u64| n as f64 / 1e6;
    println!(
        "drawing a frame: half under {:.1} ms, 99% under {:.1} ms, worst {:.1} ms",
        ms(d.value_at_quantile(0.5)),
        ms(d.value_at_quantile(0.99)),
        ms(d.max())
    );
}

fn main() {
    let started = Instant::now();
    gpui_kit::application()
        .with_assets(gpui_kit::assets::Assets)
        .run(move |cx| {
            gpui_kit::init(cx);
            Theme::change(ThemeMode::Dark, None, cx);
            cx.activate(true);
            cx.on_window_closed(|cx, _| cx.quit()).detach();
            let options = WindowOptions {
                window_bounds: Some(WindowBounds::Windowed(Bounds::centered(
                    None,
                    size(px(1000.), px(760.)),
                    cx,
                ))),
                titlebar: Some(TitlebarOptions {
                    title: Some("Crewhatch trial".into()),
                    ..Default::default()
                }),
                ..Default::default()
            };
            gpui_kit::open_window(options, cx, move |window, cx| {
                let view = cx.new(|cx| Trial::new(window, cx));
                let list = view.read(cx).list.clone();
                #[cfg(feature = "drive")]
                if std::env::var("TRIAL").as_deref() == Ok("hindi") {
                    compose(view.read(cx).input.clone(), window, cx);
                }
                window.on_next_frame(move |window, cx| {
                    println!("first frame after {} ms", started.elapsed().as_millis());
                    if std::env::var("TRIAL").as_deref() == Ok("scroll") {
                        let p = Probe {
                            from: Instant::now(),
                            last: None,
                            gaps: vec![],
                            seconds: 24,
                        };
                        probe(p, list, window, cx);
                    }
                });
                view
            })
            .detach_and_log_err(cx);
        });
}
