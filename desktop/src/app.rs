//! Which screen is open: starting, signing in, or a team.
use crate::keep::{self, Kept};
use crate::look::{self, *};
use crate::server::{Refused, Server};
use crate::sign_in::{SignIn, SignedIn};
use crate::team::{Leave, Team};
use crate::types::{Catalog, Me};
use gpui_kit::component::button::{Button, ButtonVariants};
use gpui_kit::prelude::*;
use gpui_kit::{App as Cx, *};
use serde_json::{Value, json};
use std::time::Duration;

enum Screen {
    Starting,
    SignIn(Entity<SignIn>),
    Team(Entity<Team>),
    /// Signed in, but not in any team yet.
    NoTeam,
    /// The server didn't answer, which doesn't mean the sign-in is wrong.
    Trouble(SharedString),
}

pub struct App {
    screen: Screen,
    kept: Kept,
    /// The password store has answered.
    loaded: bool,
    /// It is taking long, most likely because the system asks the person first.
    slow: bool,
    /// The system wouldn't keep the sign-in.
    forgetful: bool,
    /// Writes to the password store one after another, so the last one wins.
    saving: Option<Task<()>>,
    watch: Option<Subscription>,
}

impl App {
    pub fn new(window: &mut Window, cx: &mut Context<Self>) -> Self {
        let load = cx.background_spawn(async { keep::load() });
        cx.spawn(async move |this, cx| {
            cx.background_executor().timer(Duration::from_secs(3)).await;
            let _ = this.update(cx, |this, cx| {
                this.slow = !this.loaded;
                cx.notify();
            });
        })
        .detach();
        cx.spawn_in(window, async move |this, cx| {
            let kept = load.await;
            let _ = this.update_in(cx, |this, window, cx| {
                this.kept = kept;
                this.loaded = true;
                this.slow = false;
                if this.kept.cookie.is_empty() {
                    this.ask(None, window, cx);
                } else {
                    this.start(window, cx);
                }
            });
        })
        .detach();
        Self {
            screen: Screen::Starting,
            kept: Kept::default(),
            loaded: false,
            slow: false,
            forgetful: false,
            saving: None,
            watch: None,
        }
    }

    fn save(&mut self, cx: &mut Context<Self>) {
        let kept = self.kept.clone();
        let before = self.saving.take();
        self.saving = Some(cx.spawn(async move |this, cx| {
            if let Some(before) = before {
                before.await;
            }
            let ok = cx.background_spawn(async move { keep::save(&kept) }).await;
            let _ = this.update(cx, |this, cx| {
                this.forgetful = !ok;
                cx.notify();
            });
        }));
    }

    fn ask(&mut self, problem: Option<SharedString>, window: &mut Window, cx: &mut Context<Self>) {
        let form = cx.new(|cx| SignIn::new(&self.kept.address, problem, window, cx));
        self.watch =
            Some(
                cx.subscribe_in(&form, window, |this, _, SignedIn(server), window, cx| {
                    let same = this.kept.address == *server.address;
                    this.kept = Kept {
                        address: server.address.to_string(),
                        cookie: server.cookie.to_string(),
                        team: if same {
                            std::mem::take(&mut this.kept.team)
                        } else {
                            String::new()
                        },
                    };
                    this.save(cx);
                    this.start(window, cx);
                }),
            );
        self.screen = Screen::SignIn(form);
        cx.notify();
    }

    /// Finds out who we are and opens the team that was open last.
    fn start(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.screen = Screen::Starting;
        self.watch = None;
        cx.notify();
        let server = Server::new(&self.kept.address, &self.kept.cookie);
        cx.spawn_in(window, async move |this, cx| {
            let got: Result<(Me, Catalog), Refused> =
                async { Ok((server.get("/me").await?, server.get("/roles").await?)) }.await;
            let _ = this.update_in(cx, |this, window, cx| match got {
                Ok((me, catalog)) => this.open(server, me, catalog, window, cx),
                Err(e) if e.status == 401 => this.signed_out(window, cx),
                Err(e) => {
                    this.screen = Screen::Trouble(e.message.into());
                    cx.notify();
                }
            });
        })
        .detach();
    }

    fn open(
        &mut self,
        server: Server,
        me: Me,
        catalog: Catalog,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        cx.notify();
        let Some(team) = me
            .workspaces
            .iter()
            .find(|w| w.id == self.kept.team)
            .or(me.workspaces.first())
            .map(|w| w.id.clone())
        else {
            self.screen = Screen::NoTeam;
            return;
        };
        if self.kept.team != team {
            self.kept.team = team.clone();
            self.save(cx);
        }
        let view = cx.new(|cx| Team::new(server, me, catalog, team, window, cx));
        self.watch =
            Some(
                cx.subscribe_in(&view, window, |this, _, leave, window, cx| match leave {
                    Leave::SignOut => this.sign_out(window, cx),
                    Leave::SignedOut => this.signed_out(window, cx),
                    Leave::For(team) => {
                        this.kept.team = team.clone();
                        this.save(cx);
                        this.start(window, cx);
                    }
                    Leave::Lost => this.start(window, cx),
                }),
            );
        self.screen = Screen::Team(view);
    }

    fn forget(&mut self, cx: &mut Context<Self>) {
        self.kept.cookie.clear();
        self.save(cx);
    }

    /// The server ended the sign-in, for example after a new password.
    fn signed_out(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.forget(cx);
        self.ask(
            Some("You were signed out. Sign in again.".into()),
            window,
            cx,
        );
    }

    fn sign_out(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        let server = Server::new(&self.kept.address, &self.kept.cookie);
        // Forgotten here at once, even if the server can't be told.
        cx.spawn(async move |_, _| {
            let _ = server.post::<Value>("/auth/logout", json!({})).await;
        })
        .detach();
        self.forget(cx);
        self.ask(None, window, cx);
    }

    fn note(&self, title: &'static str, text: SharedString, buttons: Vec<Button>) -> AnyElement {
        div()
            .size_full()
            .flex()
            .flex_col()
            .items_center()
            .justify_center()
            .gap_3()
            .child(look::mark(52.))
            .child(
                div()
                    .text_xl()
                    .font_weight(FontWeight::SEMIBOLD)
                    .child(title),
            )
            .child(
                div()
                    .max_w(px(420.))
                    .text_center()
                    .text_color(rgb(SOFT))
                    .child(text),
            )
            .child(div().mt_2().flex().gap_2().children(buttons))
            .into_any_element()
    }
}

impl Render for App {
    fn render(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let other = || {
            Button::new("other")
                .secondary()
                .label("Sign in to another server")
                .on_click(cx.listener(|this, _, window, cx| this.sign_out(window, cx)))
        };
        let again = |label: &'static str| {
            Button::new("again")
                .primary()
                .label(label)
                .on_click(cx.listener(|this, _, window, cx| this.start(window, cx)))
        };
        let screen = match &self.screen {
            Screen::Starting => div()
                .size_full()
                .flex()
                .flex_col()
                .gap_4()
                .items_center()
                .justify_center()
                .child(look::mark(64.))
                .when(self.slow, |d| {
                    d.child(div().max_w(px(420.)).text_center().text_color(rgb(SOFT)).child(
                        "Waiting for this computer's password store. It may be asking you whether Crewhatch can open your saved sign-in.",
                    ))
                })
                .into_any_element(),
            Screen::SignIn(form) => form.clone().into_any_element(),
            Screen::Team(team) => team.clone().into_any_element(),
            Screen::Trouble(why) => self.note(
                "Crewhatch didn't open",
                why.clone(),
                vec![again("Try again"), other()],
            ),
            Screen::NoTeam => {
                let address = self.kept.address.clone();
                self.note(
                    "You aren't in a team yet",
                    "Make one in your browser, or open the invite link someone sent you. Then come back here.".into(),
                    vec![
                        Button::new("web")
                            .primary()
                            .label("Open in the browser")
                            .on_click(move |_, _, cx: &mut Cx| cx.open_url(&address)),
                        again("Look again"),
                        other(),
                    ],
                )
            }
        };
        div()
            .size_full()
            .flex()
            .flex_col()
            .bg(rgb(VOID))
            .text_color(rgb(INK))
            .text_size(px(15.))
            .child(div().flex_1().min_h_0().child(screen))
            .when(
                self.forgetful && !matches!(self.screen, Screen::SignIn(_)),
                |d| {
                    d.child(
                        div()
                            .px_4()
                            .py_2()
                            .border_t_1()
                            .border_color(rgb(LINE))
                            .text_sm()
                            .text_color(rgb(SOFT))
                            .child("This computer's password store isn't available, so you'll need to sign in again next time."),
                    )
                },
            )
    }
}
