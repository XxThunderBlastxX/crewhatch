//! One team: its chats on the left, the open one on the right, kept live.
mod files;
mod notices;
mod sending;

use crate::compose::{Composer, Said};
use crate::history::{Change, History};
use crate::look::{self, *};
use crate::server::{Refused, Server};
use crate::text;
use crate::types::{
    Bot, Catalog, Channel, Event, Me, Member, Message, Notice, Page, Role, Workspace,
};
use files::{Keeping, Picture};
use gpui_kit::assets::IconName as Icons;
use gpui_kit::component::button::{Button, ButtonVariants};
use gpui_kit::component::input;
use gpui_kit::component::menu::{DropdownMenu, PopupMenuItem};
use gpui_kit::component::message_scroller::{MessageScroller, MessageScrollerState};
use gpui_kit::component::{Icon, IconName, Sizable};
use gpui_kit::prelude::*;
use gpui_kit::{App as Cx, Role as Aria, *};
use jiff::{Timestamp, ToSpan, tz::TimeZone};
use sending::Unsent;
use serde_json::{Value, json};
use std::collections::{HashMap, HashSet, VecDeque};
use std::time::Duration;

/// Why the team screen closes.
pub enum Leave {
    SignOut,
    /// The server ended the sign-in.
    SignedOut,
    For(String),
    /// We are no longer in this team.
    Lost,
}

/// A chat, or one thread in it.
#[derive(Clone, PartialEq, Eq, Hash)]
struct Place {
    channel: String,
    /// The first message of the thread.
    thread: Option<String>,
}

impl Place {
    fn channel(id: &str) -> Self {
        Self {
            channel: id.into(),
            thread: None,
        }
    }
    fn thread(channel: &str, first: &str) -> Self {
        Self {
            channel: channel.into(),
            thread: Some(first.into()),
        }
    }
}

/// The rows of its list are a line above the messages, the messages, and then
/// what isn't sent yet.
struct Chat {
    /// Nothing until the first page is here.
    history: Option<History>,
    list: Entity<MessageScrollerState>,
    loading: bool,
    problem: Option<SharedString>,
    /// Made when it is first shown.
    composer: Option<(Entity<Composer>, Subscription)>,
    unsent: Vec<Unsent>,
    sending: bool,
    /// The last message we told the server we read.
    read: i64,
}

impl Chat {
    fn messages(&self) -> &[Message] {
        self.history.as_ref().map_or(&[], |h| &h.messages)
    }
}

pub struct Team {
    server: Server,
    me: Me,
    id: String,
    roles: HashMap<String, Role>,
    w: Option<Workspace>,
    open: Option<String>,
    /// The thread beside the open chat.
    thread: Option<String>,
    /// The notices are shown in place of the chat.
    inbox: bool,
    /// A thread fits beside its chat. Otherwise it covers it.
    wide: bool,
    /// The message box that was just opened gets the keyboard.
    focus: bool,
    /// A message to show once its chat is loaded.
    jump: Option<(Place, String)>,
    chats: HashMap<Place, Chat>,
    notices: Vec<Notice>,
    unread: usize,
    /// Counts how often they were asked for.
    asked: u32,
    /// Notices we told the server about, so each is told once.
    seen: HashSet<String>,
    /// Pop-ups that can still be on the screen, to take away when read.
    popups: Vec<(Place, SharedString)>,
    pictures: HashMap<String, Picture>,
    keeping: HashMap<String, Keeping>,
    /// What just arrived. A message can land after the server read a page and
    /// before the page gets here, and nothing would send it again.
    recent: VecDeque<Message>,
    /// The answers being written right now, by message.
    partials: HashMap<String, SharedString>,
    /// The connection was lost and isn't back yet.
    down: bool,
    /// Counts connections. A page asked for during an older one can have a gap.
    connection: u32,
    refreshing: bool,
    refresh_again: bool,
    problem: Option<SharedString>,
    _keep: Vec<Subscription>,
    _live: Task<()>,
}

impl EventEmitter<Leave> for Team {}

/// Enough that no page request takes longer than this many messages.
const RECENT: usize = 500;

impl Team {
    pub fn new(
        server: Server,
        me: Me,
        catalog: Catalog,
        id: String,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Self {
        let back = cx.observe_window_activation(window, |this, window, cx| {
            if window.is_window_active() {
                // What was read on another device meanwhile isn't sent to us.
                this.refresh(cx);
                this.mark_read(window, cx);
            }
        });
        Self::listen_for_clicks(window, cx);
        let live = cx.spawn_in(window, async move |this, cx| live(this, cx).await);
        let mut team = Self {
            server,
            me,
            id,
            roles: catalog
                .roles
                .into_iter()
                .map(|r| (r.id.clone(), r))
                .collect(),
            w: None,
            open: None,
            thread: None,
            inbox: false,
            wide: true,
            focus: false,
            jump: None,
            chats: HashMap::new(),
            notices: vec![],
            unread: 0,
            asked: 0,
            seen: HashSet::new(),
            popups: vec![],
            pictures: HashMap::new(),
            keeping: HashMap::new(),
            recent: VecDeque::new(),
            partials: HashMap::new(),
            down: false,
            connection: 0,
            refreshing: false,
            refresh_again: false,
            problem: None,
            _keep: vec![back],
            _live: live,
        };
        team.refresh(cx);
        team
    }

    /// Asks for the team again: who is in it, its chats, and what is unread.
    fn refresh(&mut self, cx: &mut Context<Self>) {
        if self.refreshing {
            self.refresh_again = true;
            return;
        }
        self.refreshing = true;
        self.load_notices(cx);
        let (server, path) = (self.server.clone(), format!("/workspaces/{}", self.id));
        cx.spawn(async move |this, cx| {
            let got: Result<Workspace, Refused> = server.get(&path).await;
            let _ = this.update(cx, |this, cx| {
                this.refreshing = false;
                match got {
                    Ok(w) => this.show(w, cx),
                    Err(e) if e.status == 401 => this.leave(Leave::SignedOut, cx),
                    Err(e) if matches!(e.status, 403 | 404) => this.leave(Leave::Lost, cx),
                    Err(e) if this.w.is_none() => this.problem = Some(e.message.into()),
                    // The connection line already says it when the server is away.
                    Err(_) => {}
                }
                if std::mem::take(&mut this.refresh_again) {
                    this.refresh(cx);
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn show(&mut self, mut w: Workspace, cx: &mut Context<Self>) {
        self.problem = None;
        // This answer may be older than what the live connection brought.
        if let Some(old) = &self.w {
            for c in &mut w.channels {
                if let Some(o) = old.channels.iter().find(|o| o.id == c.id) {
                    c.top_seq = c.top_seq.max(o.top_seq);
                    c.read_seq = c.read_seq.max(o.read_seq);
                }
            }
        }
        let ours: HashSet<_> = w.channels.iter().map(|c| c.id.clone()).collect();
        self.chats.retain(|place, _| ours.contains(&place.channel));
        if self.open.as_ref().is_some_and(|id| !ours.contains(id)) {
            self.open = None;
            self.thread = None;
        }
        let first = w
            .channels
            .iter()
            .find(|c| c.kind == "channel")
            .or(w.channels.first())
            .map(|c| c.id.clone());
        self.w = Some(w);
        for (place, chat) in &self.chats {
            if let Some((composer, _)) = &chat.composer {
                let names = self.names(&place.channel);
                composer.update(cx, |c, cx| c.set_names(names, cx));
            }
        }
        if self.open.is_none()
            && let Some(first) = first
        {
            self.go(first, cx);
        }
    }

    fn channel(&self, id: &str) -> Option<&Channel> {
        self.w.as_ref()?.channels.iter().find(|c| c.id == id)
    }
    fn channel_mut(&mut self, id: &str) -> Option<&mut Channel> {
        self.w.as_mut()?.channels.iter_mut().find(|c| c.id == id)
    }
    fn bot(&self, id: &str) -> Option<&Bot> {
        self.w.as_ref()?.bots.iter().find(|b| b.id == id)
    }
    fn member(&self, id: &str) -> Option<&Member> {
        self.w.as_ref()?.members.iter().find(|m| m.id == id)
    }
    fn color(&self, bot: &Bot) -> &str {
        self.roles.get(&bot.role_id).map_or("", |r| &r.color)
    }
    /// The other person in a private chat with one.
    fn other(&self, c: &Channel) -> Option<&Member> {
        let id = c.user_ids.iter().find(|id| **id != self.me.id)?;
        self.member(id)
    }

    /// The open chat, and the thread beside it.
    fn chat_place(&self) -> Option<Place> {
        self.open.as_deref().map(Place::channel)
    }
    fn thread_place(&self) -> Option<Place> {
        Some(Place::thread(self.open.as_ref()?, self.thread.as_ref()?))
    }
    /// What someone can see now.
    fn shown(&self) -> Vec<Place> {
        if self.inbox {
            return vec![];
        }
        let thread = self.thread_place();
        let chat = self.chat_place().filter(|_| self.wide || thread.is_none());
        chat.into_iter().chain(thread).collect()
    }

    fn go(&mut self, id: String, cx: &mut Context<Self>) {
        self.problem = None;
        self.inbox = false;
        self.focus = true;
        if self.open.as_ref() != Some(&id) {
            self.thread = None;
        }
        self.start(Place::channel(&id), cx);
        self.open = Some(id);
        cx.notify();
    }

    /// Opens the thread under a message of the open chat.
    fn go_thread(&mut self, first: String, cx: &mut Context<Self>) {
        let Some(channel) = &self.open else { return };
        self.start(Place::thread(channel, &first), cx);
        self.thread = Some(first);
        self.focus = true;
        cx.notify();
    }

    fn close_thread(&mut self, cx: &mut Context<Self>) {
        self.thread = None;
        self.focus = true;
        cx.notify();
    }

    fn start(&mut self, place: Place, cx: &mut Context<Self>) {
        if self.chats.contains_key(&place) {
            return;
        }
        let chat = Chat {
            history: None,
            list: cx.new(|cx| MessageScrollerState::new(1, cx)),
            loading: false,
            problem: None,
            composer: None,
            unsent: vec![],
            sending: false,
            read: 0,
        };
        self.chats.insert(place.clone(), chat);
        self.load(place, cx);
    }

    /// Opens the chat with one teammate or person, and makes it if it's new.
    fn talk_to(
        &mut self,
        bot: Option<String>,
        user: Option<String>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let Some(w) = &self.w else { return };
        let found = w
            .channels
            .iter()
            .filter(|c| c.kind == "dm")
            .find(|c| match (&bot, &user) {
                (Some(bot), _) => c.bot_ids.contains(bot),
                (_, Some(user)) => c.bot_ids.is_empty() && c.user_ids.contains(user),
                _ => false,
            });
        if let Some(c) = found {
            let id = c.id.clone();
            self.go(id, cx);
            return self.mark_read(window, cx);
        }
        let server = self.server.clone();
        let path = format!("/workspaces/{}/dms", self.id);
        let body = match &bot {
            Some(id) => json!({ "bot_id": id }),
            None => json!({ "user_id": user }),
        };
        cx.spawn(async move |this, cx| {
            let made: Result<Channel, Refused> = server.post(&path, body).await;
            let _ = this.update(cx, |this, cx| {
                match made {
                    Ok(mut c) => {
                        let id = c.id.clone();
                        // The answer leaves out who is in it, which we know.
                        for (list, who) in [(&mut c.bot_ids, bot), (&mut c.user_ids, user)] {
                            list.extend(who.filter(|id| !list.contains(id)));
                        }
                        if this.channel(&id).is_none()
                            && let Some(w) = &mut this.w
                        {
                            w.channels.push(c);
                        }
                        this.go(id, cx);
                    }
                    Err(e) => this.problem = Some(e.message.into()),
                }
                cx.notify();
            });
        })
        .detach();
    }

    /// Loads the newest page of a chat, or the one before what is loaded. A
    /// thread comes whole, and again after a lost connection.
    fn load(&mut self, place: Place, cx: &mut Context<Self>) {
        let Some(chat) = self.chats.get_mut(&place) else {
            return;
        };
        if chat.loading {
            return;
        }
        chat.loading = true;
        chat.problem = None;
        let before = chat
            .history
            .as_ref()
            .and_then(|h| h.messages.first())
            .map(|m| m.seq);
        let started = self.connection;
        let server = self.server.clone();
        let id = &place.channel;
        let path = match (&place.thread, before) {
            (Some(first), _) => format!("/channels/{id}/threads/{first}"),
            (None, Some(seq)) => format!("/channels/{id}/messages?before={seq}"),
            (None, None) => format!("/channels/{id}/messages"),
        };
        cx.spawn(async move |this, cx| {
            let got: Result<Page, Refused> = server.get(&path).await;
            let _ = this.update(cx, |this, cx| {
                cx.notify();
                let connection = this.connection;
                let Some(chat) = this.chats.get_mut(&place) else {
                    return;
                };
                chat.loading = false;
                let page = match got {
                    Ok(page) => page,
                    Err(e) => {
                        chat.problem = Some(e.message.into());
                        let list = chat.list.clone();
                        return list.update(cx, |l, cx| {
                            l.remeasure_items(0..1, cx);
                        });
                    }
                };
                if place.thread.is_some() && chat.history.is_some() {
                    for m in page.messages {
                        this.take(m, cx);
                    }
                    return;
                }
                if let Some(history) = &mut chat.history {
                    let n = history.older(page);
                    return chat.list.update(cx, |l, cx| {
                        let at_top = !l.is_following_tail() && l.logical_scroll_top().item_ix == 0;
                        l.splice(1..1, n, cx);
                        // The first line and the day above the old first row.
                        l.remeasure_items(0..1, cx);
                        if l.item_count() > n + 1 {
                            l.remeasure_items(n + 1..n + 2, cx);
                        }
                        // Stay at the message someone was reading.
                        if at_top && n > 0 {
                            l.scroll_to_item(n + 1, cx);
                        }
                    });
                }
                // Something may have been said between that page and the
                // connection we have now, so ask once more.
                if connection != started {
                    return this.load(place, cx);
                }
                let mut history = History::new(page, place.thread.clone());
                for m in this.recent.iter().filter(|m| m.channel_id == place.channel) {
                    history.take(m);
                }
                chat.unsent
                    .retain(|u| !history.messages.iter().any(|m| u.is(m)));
                let count = 1 + history.messages.len() + chat.unsent.len();
                chat.history = Some(history);
                chat.list.update(cx, |l, cx| l.reset(count, cx));
                this.try_jump(cx);
            });
        })
        .detach();
    }

    fn receive(&mut self, event: Event, front: bool, cx: &mut Context<Self>) {
        match event {
            Event::Message(m) => self.take(*m, cx),
            Event::Partial { id, body } => {
                for chat in self.chats.values() {
                    let Some(history) = &chat.history else {
                        continue;
                    };
                    if let Some(at) = history.messages.iter().rposition(|m| m.id == id) {
                        chat.list.update(cx, |l, cx| {
                            l.remeasure_items(at + 1..at + 2, cx);
                        });
                    }
                }
                self.partials.insert(id, body);
            }
            Event::Presence { user_id, online } => {
                if let Some(w) = &mut self.w
                    && let Some(m) = w.members.iter_mut().find(|m| m.id == user_id)
                {
                    m.online = online;
                }
            }
            Event::Workspace => self.refresh(cx),
            Event::Notify(n) => self.notify(*n, front, cx),
        }
    }

    fn take(&mut self, m: Message, cx: &mut Context<Self>) {
        if m.status != "working" {
            self.partials.remove(&m.id);
        }
        let mut places = vec![Place {
            channel: m.channel_id.clone(),
            thread: m.thread_id.clone(),
        }];
        if m.thread_id.is_none() {
            // It can also be the first message of a thread.
            places.push(Place::thread(&m.channel_id, &m.id));
        }
        for place in places {
            let Some(chat) = self.chats.get_mut(&place) else {
                continue;
            };
            if let Some(history) = &mut chat.history {
                let change = history.take(&m);
                chat.list.update(cx, |l, cx| {
                    // Row 0 is the line above the first message.
                    let at = match change {
                        Some(Change::Added(at)) => {
                            l.splice(at + 1..at + 1, 1, cx);
                            at + 1
                        }
                        Some(Change::Changed(at)) => at + 1,
                        None => return,
                    };
                    // The next one may now show its name or day differently.
                    let end = (at + 2).min(l.item_count());
                    l.remeasure_items(at..end, cx);
                });
            }
            if let Some(at) = chat.unsent.iter().position(|u| u.is(&m)) {
                chat.drop_unsent(at, cx);
            }
        }
        if m.thread_id.is_none() {
            let mine = m.user_id.as_ref() == Some(&self.me.id);
            let known = self.w.is_some();
            match self.channel_mut(&m.channel_id) {
                Some(c) => {
                    // What I wrote somewhere else isn't news to me.
                    if mine && c.read_seq >= c.top_seq {
                        c.read_seq = c.read_seq.max(m.seq);
                    }
                    c.top_seq = c.top_seq.max(m.seq);
                }
                // The first message of a chat someone just started with us.
                None if known => self.refresh(cx),
                None => {}
            }
        }
        self.recent.push_back(m);
        if self.recent.len() > RECENT {
            self.recent.pop_front();
        }
    }

    /// Who is at work, as far as the chats opened so far can tell.
    fn busy(&self) -> HashMap<&str, bool> {
        let mut busy = HashMap::new();
        let fresh = Timestamp::now() - 24.hours();
        for history in self.chats.values().filter_map(|c| c.history.as_ref()) {
            for m in history.messages.iter().rev().take(50) {
                let Some((id, asks)) = doing(m, fresh) else {
                    continue;
                };
                *busy.entry(id).or_default() |= asks;
            }
        }
        busy
    }
}

/// Which teammate a message keeps busy, and whether it waits for a yes.
fn doing(m: &Message, fresh: Timestamp) -> Option<(&str, bool)> {
    let bot = m.bot_id.as_deref();
    let state = |waiting: bool, working: bool| match bot {
        // Nobody can approve it after a day.
        Some(bot) if waiting && m.created_at > fresh => Some((bot, true)),
        Some(bot) if working => Some((bot, false)),
        _ => None,
    };
    if let Some(a) = &m.action {
        let working = matches!(a.status.as_str(), "approved" | "running");
        return state(a.status == "waiting", working);
    }
    if let Some(j) = &m.job {
        return state(j.status == "proposed", j.status == "running");
    }
    if let Some(r) = &m.request {
        return (r.status == "working").then_some((r.to_bot.as_str(), false));
    }
    state(false, m.status == "working")
}

/// Keeps the team connected until its screen closes.
async fn live(this: WeakEntity<Team>, cx: &mut AsyncWindowContext) {
    let mut tries = 0;
    loop {
        let Ok((server, id)) = this.read_with(cx, |t, _| (t.server.clone(), t.id.clone())) else {
            return;
        };
        if let Ok(mut events) = server.live(&id).await
            && catch_up(&this, &server, cx).await.is_ok()
        {
            tries = 0;
            while let Some(first) = events.recv().await {
                let gone = this.update_in(cx, |this, window, cx| {
                    // Everything that is waiting, so it is drawn once.
                    let front = window.is_window_active();
                    this.receive(first, front, cx);
                    while let Ok(next) = events.try_recv() {
                        this.receive(next, front, cx);
                    }
                    this.mark_read(window, cx);
                    cx.notify();
                });
                if gone.is_err() {
                    return;
                }
            }
        }
        // Also finds out whether we were signed out or taken off the team.
        let gone = this.update(cx, |this, cx| {
            this.down = true;
            this.refresh(cx);
            cx.notify();
        });
        if gone.is_err() {
            return;
        }
        let chance = Timestamp::now().subsec_nanosecond() as f64 / 1e9;
        let wait = pause(tries, chance);
        tries += 1;
        cx.background_executor().timer(wait).await;
    }
}

/// How long to wait before the next try: longer each time, up to about 15
/// seconds. Chance, from 0 to 1, spreads everyone out after a server restarts.
fn pause(tries: i32, chance: f64) -> Duration {
    let longest = (500. * 2f64.powi(tries.min(10))).min(15_000.);
    Duration::from_millis((longest * (0.7 + chance * 0.6)).round() as u64)
}

/// Asks every loaded chat for what changed while there was no connection.
async fn catch_up(
    this: &WeakEntity<Team>,
    server: &Server,
    cx: &mut AsyncWindowContext,
) -> Result<(), Refused> {
    let gone = || Refused {
        status: 0,
        message: String::new(),
    };
    let loaded: Vec<(String, i64)> = this
        .update(cx, |this, _| {
            this.connection += 1;
            this.chats
                .iter()
                .filter(|(place, _)| place.thread.is_none())
                .filter_map(|(place, c)| {
                    Some((place.channel.clone(), c.history.as_ref()?.last_rev))
                })
                .collect()
        })
        .map_err(|_| gone())?;
    for (id, mut since) in loaded {
        loop {
            let path = format!("/channels/{id}/messages?since={since}");
            let page: Page = match server.get(&path).await {
                Ok(page) => page,
                // No longer ours to see.
                Err(e) if e.status == 404 => {
                    let _ = this.update(cx, |this, _| {
                        this.chats.retain(|place, _| place.channel != id);
                    });
                    break;
                }
                Err(e) => return Err(e),
            };
            let last = page.messages.iter().map(|m| m.rev).max();
            let more = page.more;
            this.update(cx, |this, cx| {
                for m in page.messages {
                    this.take(m, cx);
                }
            })
            .map_err(|_| gone())?;
            match last {
                Some(rev) if more && rev > since => since = rev,
                _ => break,
            }
        }
    }
    this.update_in(cx, |this, window, cx| {
        this.down = false;
        // An answer whose end we missed is already in its message.
        this.partials.clear();
        this.pictures.retain(|_, p| !matches!(p, Picture::Broken));
        this.refresh(cx);
        this.mark_read(window, cx);
        // Chats that couldn't load while the server was away. Threads come
        // again, because their chat may not have been loaded to catch up.
        let again: Vec<_> = this
            .chats
            .iter()
            .filter(|(place, c)| (c.history.is_none() || place.thread.is_some()) && !c.loading)
            .map(|(place, _)| place.clone())
            .collect();
        for place in again {
            this.load(place, cx);
        }
        cx.notify();
    })
    .map_err(|_| gone())
}

impl Render for Team {
    fn render(&mut self, window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        self.wide = window.viewport_size().width >= px(1020.);
        // A chat that has just opened or loaded is read from now on.
        if window.is_window_active() && self.shown().iter().any(|p| self.news(p)) {
            cx.defer_in(window, |this, window, cx| this.mark_read(window, cx));
        }
        self.prepare(window, cx);
        let Some(w) = self.w.clone() else {
            return div()
                .size_full()
                .flex()
                .flex_col()
                .gap_3()
                .items_center()
                .justify_center()
                .child(look::mark(64.))
                .children(self.problem.clone().map(look::problem))
                .into_any_element();
        };
        div()
            .size_full()
            .flex()
            .child(self.sidebar(&w, cx))
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .m_2()
                    .ml_0()
                    .rounded(px(16.))
                    .border_1()
                    .border_color(rgb(LINE))
                    .bg(rgb(PAPER))
                    .overflow_hidden()
                    .child(if self.inbox {
                        self.inbox(cx)
                    } else {
                        self.room(cx)
                    }),
            )
            .into_any_element()
    }
}

struct Line {
    key: String,
    icon: AnyElement,
    name: SharedString,
    note: &'static str,
    under: Option<(SharedString, u32)>,
    unread: bool,
    active: bool,
}

impl Team {
    fn sidebar(&self, w: &Workspace, cx: &mut Context<Self>) -> impl IntoElement {
        let guest = w.role == "guest";
        let busy = self.busy();
        let unread = |c: Option<&Channel>| c.is_some_and(|c| c.top_seq > c.read_seq);
        let active = |c: Option<&Channel>| {
            c.is_some_and(|c| !self.inbox && Some(&c.id) == self.open.as_ref())
        };
        let dm = |f: &dyn Fn(&Channel) -> bool| {
            w.channels.iter().find(|c| c.kind == "dm" && f(c)).cloned()
        };

        let mut channels = vec![];
        for c in w.channels.iter().filter(|c| c.kind == "channel") {
            let id = c.id.clone();
            let icon = if c.private {
                gpui_kit::assets::IconName::Lock
            } else {
                gpui_kit::assets::IconName::Hash
            };
            channels.push(
                line(Line {
                    key: c.id.clone(),
                    icon: Icon::new(icon)
                        .size(px(16.))
                        .text_color(rgb(SOFT))
                        .into_any_element(),
                    name: c.name.clone(),
                    note: if c.private { "private" } else { "" },
                    under: None,
                    unread: unread(Some(c)),
                    active: active(Some(c)),
                })
                .on_click(cx.listener(move |this, _, window, cx| {
                    this.go(id.clone(), cx);
                    this.mark_read(window, cx);
                })),
            );
        }

        let mut bots = vec![];
        for b in &w.bots {
            let chat = dm(&|c| c.bot_ids.contains(&b.id));
            let under = match busy.get(b.id.as_str()) {
                Some(true) => ("Needs a yes".into(), YOLK),
                Some(false) => ("Working".into(), LEAF),
                None => {
                    let role = self.roles.get(&b.role_id);
                    (role.map(|r| r.title.clone()).unwrap_or_default(), SOFT)
                }
            };
            let row = line(Line {
                key: b.id.clone(),
                icon: look::bot(&b.name, self.color(b), 32.).into_any_element(),
                name: b.name.clone(),
                note: "",
                under: Some(under),
                unread: unread(chat.as_ref()),
                active: active(chat.as_ref()),
            });
            let id = b.id.clone();
            bots.push(row.when(!guest, |d| {
                d.on_click(cx.listener(move |this, _, window, cx| {
                    this.talk_to(Some(id.clone()), None, window, cx)
                }))
            }));
        }

        let mut people = vec![];
        for m in &w.members {
            let me = m.id == self.me.id;
            // Guests have no private chats, on either side.
            let alone = me || guest || m.role == "guest";
            let chat = (!alone)
                .then(|| dm(&|c| c.bot_ids.is_empty() && c.user_ids.contains(&m.id)))
                .flatten();
            let face = div()
                .relative()
                .child(look::person(&m.name, 26.))
                .when(m.online, |d| {
                    d.child(
                        div()
                            .absolute()
                            .right(px(-3.))
                            .bottom(px(-3.))
                            .size(px(11.))
                            .rounded_full()
                            .border_2()
                            .border_color(rgb(VOID))
                            .bg(rgb(LEAF)),
                    )
                });
            let row = line(Line {
                key: m.id.clone(),
                icon: face.into_any_element(),
                name: m.name.clone(),
                note: match (me, m.role.as_str()) {
                    (true, _) => "you",
                    (_, "guest") => "guest",
                    _ => "",
                },
                under: None,
                unread: unread(chat.as_ref()),
                active: active(chat.as_ref()),
            });
            let id = m.id.clone();
            people.push(row.when(!alone, |d| {
                d.on_click(cx.listener(move |this, _, window, cx| {
                    this.talk_to(None, Some(id.clone()), window, cx)
                }))
            }));
        }

        div()
            .w(px(272.))
            .flex_shrink_0()
            .flex()
            .flex_col()
            .child(div().px_3().pt_3().child(self.team_menu(w, cx)))
            .child(div().px_3().pt_2().child(self.inbox_line(cx)))
            .child(
                div()
                    .id("chats")
                    .flex_1()
                    .min_h_0()
                    .overflow_y_scroll()
                    .px_3()
                    .pb_4()
                    .child(section("Channels", channels))
                    .child(section("AI teammates", bots))
                    .child(section("People", people)),
            )
    }

    /// The team's name, with the other teams and signing out behind it.
    fn team_menu(&self, w: &Workspace, cx: &mut Context<Self>) -> impl IntoElement {
        let me = cx.entity();
        let (teams, email, now) = (
            self.me.workspaces.clone(),
            self.me.email.clone(),
            self.id.clone(),
        );
        Button::new("team-menu")
            .ghost()
            .w_full()
            .h(px(44.))
            .justify_start()
            .accessibility_label(format!("{}, team menu", w.name))
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2p5()
                    .w_full()
                    .min_w_0()
                    .child(look::mark(28.))
                    .child(
                        div()
                            .min_w_0()
                            .truncate()
                            .text_size(px(17.))
                            .font_weight(FontWeight::SEMIBOLD)
                            .child(w.name.clone()),
                    )
                    .child(
                        Icon::new(IconName::ChevronDown)
                            .size(px(15.))
                            .text_color(rgb(SOFT)),
                    ),
            )
            .dropdown_menu(move |mut menu, _, _| {
                if teams.len() > 1 {
                    for t in &teams {
                        let (me, id) = (me.clone(), t.id.clone());
                        let current = t.id == now;
                        menu = menu.item(
                            PopupMenuItem::new(t.name.clone())
                                .checked(current)
                                .on_click(move |_, _, cx| {
                                    if !current {
                                        me.update(cx, |t, cx| t.leave(Leave::For(id.clone()), cx));
                                    }
                                }),
                        );
                    }
                    menu = menu.separator();
                }
                let me = me.clone();
                menu.label(email.clone()).item(
                    PopupMenuItem::new("Sign out")
                        .icon(gpui_kit::assets::IconName::LogOut)
                        .on_click(move |_, _, cx| {
                            me.update(cx, |t, cx| t.leave(Leave::SignOut, cx));
                        }),
                )
            })
    }

    /// The open chat, with the open thread beside it or over it.
    fn room(&self, cx: &mut Context<Self>) -> AnyElement {
        let Some(c) = self.open.as_ref().and_then(|id| self.channel(id)) else {
            return div()
                .p_5()
                .text_color(rgb(SOFT))
                .child("There are no chats here yet.")
                .into_any_element();
        };
        let thread = self.thread_place();
        div()
            .size_full()
            .flex()
            .flex_col()
            .children(self.down.then(|| {
                div()
                    .id("down")
                    .role(Aria::Status)
                    .aria_label("No connection. Trying again.")
                    .px_5()
                    .py_1p5()
                    .text_sm()
                    .text_color(rgb(YOLK))
                    .border_b_1()
                    .border_color(rgb(LINE))
                    .child("No connection. Trying again.")
            }))
            .children(
                self.problem
                    .clone()
                    .map(|p| div().px_5().py_2().child(look::problem(p))),
            )
            .child(
                div()
                    .flex_1()
                    .min_h_0()
                    .flex()
                    .when(self.wide || thread.is_none(), |d| {
                        let place = Place::channel(&c.id);
                        d.child(self.column(c, place, cx).flex_1())
                    })
                    .when_some(thread, |d, place| {
                        let side = self.column(c, place, cx);
                        d.child(if self.wide {
                            side.w(px(400.))
                                .flex_shrink_0()
                                .border_l_1()
                                .border_color(rgb(LINE))
                        } else {
                            side.flex_1()
                        })
                    }),
            )
            .into_any_element()
    }

    fn column(&self, c: &Channel, place: Place, cx: &mut Context<Self>) -> Stateful<Div> {
        let (mut name, mut about) = self.title(c);
        let in_thread = place.thread.is_some();
        if in_thread {
            about = match c.kind.as_str() {
                "channel" => format!("In #{}", c.name).into(),
                _ => format!("With {name}").into(),
            };
            name = "Thread".into();
        }
        let web = format!("{}/w/{}/c/{}", self.server.address, self.id, c.id);
        let id: SharedString = match &place.thread {
            Some(first) => format!("thread-{first}").into(),
            None => format!("messages-{}", c.id).into(),
        };
        let me = cx.entity();
        let chat = self.chats.get(&place);
        let list = chat.map(|chat| {
            let place = place.clone();
            MessageScroller::new(id.clone(), chat.list.clone(), move |i, _, cx| {
                row(&me, &place, i, cx)
            })
            .with_row_style(StyleRefinement::default().p_0())
        });
        let composer = chat.and_then(|chat| Some(chat.composer.as_ref()?.0.clone()));
        let drop_here = composer.clone();
        div()
            .id(ElementId::Name(format!("column-{id}").into()))
            .h_full()
            .min_w_0()
            .flex()
            .flex_col()
            .when(in_thread, |d| {
                d.on_action(cx.listener(|this, _: &input::Escape, _, cx| this.close_thread(cx)))
            })
            .drag_over::<ExternalPaths>(|s, _, _, _| s.bg(rgb(RAISED)))
            .on_drop(move |paths: &ExternalPaths, window, cx| {
                if let Some(composer) = &drop_here {
                    composer.update(cx, |c, cx| {
                        c.add_paths(paths.paths(), cx);
                        c.focus(window, cx);
                    });
                }
            })
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_3()
                    .h(px(56.))
                    .flex_shrink_0()
                    .pl_5()
                    .pr_3()
                    .border_b_1()
                    .border_color(rgb(LINE))
                    .child(
                        div()
                            .flex_shrink_0()
                            .font_weight(FontWeight::SEMIBOLD)
                            .child(name),
                    )
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .truncate()
                            .text_sm()
                            .text_color(rgb(SOFT))
                            .child(about),
                    )
                    .child(if in_thread {
                        Button::new("close-thread")
                            .ghost()
                            .icon(Icons::X)
                            .tooltip("Close the thread")
                            .accessibility_label("Close the thread")
                            .on_click(cx.listener(|this, _, _, cx| this.close_thread(cx)))
                    } else {
                        Button::new("web")
                            .ghost()
                            .small()
                            .label("Open in the browser")
                            .on_click(move |_, _, cx| cx.open_url(&web))
                    }),
            )
            .child(div().flex_1().min_h_0().children(list))
            .children(composer)
    }

    fn title(&self, c: &Channel) -> (SharedString, SharedString) {
        if c.kind == "channel" {
            return (format!("# {}", c.name).into(), c.topic.clone());
        }
        if let Some(b) = c.bot_ids.first().and_then(|id| self.bot(id)) {
            let role = self.roles.get(&b.role_id);
            return (
                b.name.clone(),
                role.map(|r| r.title.clone()).unwrap_or_default(),
            );
        }
        match self.other(c) {
            Some(m) => (m.name.clone(), "".into()),
            None => ("Someone who left".into(), "".into()),
        }
    }
}

fn section(title: &'static str, rows: Vec<Stateful<Div>>) -> impl IntoElement {
    div()
        .id(title)
        .role(Aria::Group)
        .aria_label(title)
        .mt_5()
        .flex()
        .flex_col()
        .gap_0p5()
        .child(
            div()
                .px_2p5()
                .pb_1()
                .text_size(px(13.))
                .font_weight(FontWeight::MEDIUM)
                .text_color(rgb(SOFT))
                .child(title),
        )
        .children(rows)
}

/// One chat in the sidebar.
fn line(l: Line) -> Stateful<Div> {
    let mut label = l.name.to_string();
    if !l.note.is_empty() {
        label += &format!(", {}", l.note);
    }
    if let Some((under, _)) = &l.under {
        label += &format!(", {under}");
    }
    if l.unread {
        label += ", unread";
    }
    let wide = if l.under.is_some() { 32. } else { 26. };
    div()
        .id(ElementId::Name(format!("chat-{}", l.key).into()))
        .role(Aria::Button)
        .aria_label(label)
        .aria_selected(l.active)
        .tab_index(0)
        .flex()
        .items_center()
        .gap_2p5()
        .px_2()
        .py_1p5()
        .rounded(px(12.))
        .border_1()
        .border_color(transparent_black())
        .focus_visible(|s| s.border_color(rgb(EDGE)))
        .when(l.active, |d| d.bg(rgb(NEST)))
        .when(!l.active, |d| d.hover(|s| s.bg(rgb(RAISED))))
        .child(div().w(px(wide)).flex().justify_center().child(l.icon))
        .child(
            div()
                .flex_1()
                .min_w_0()
                .child(
                    div()
                        .flex()
                        .gap_1p5()
                        .child(
                            div()
                                .min_w_0()
                                .truncate()
                                .when(l.unread, |d| d.font_weight(FontWeight::SEMIBOLD))
                                .child(l.name),
                        )
                        .when(matches!(l.note, "you" | "guest"), |d| {
                            d.child(div().text_sm().text_color(rgb(SOFT)).child(l.note))
                        }),
                )
                .children(l.under.map(|(text, color)| {
                    div()
                        .truncate()
                        .text_size(px(13.))
                        .text_color(rgb(color))
                        .child(text)
                })),
        )
        .when(l.unread, |d| {
            d.child(
                div()
                    .size(px(8.))
                    .flex_shrink_0()
                    .rounded_full()
                    .bg(rgb(YOLK)),
            )
        })
}

fn row(me: &Entity<Team>, place: &Place, i: usize, cx: &mut Cx) -> AnyElement {
    let team = me.read(cx);
    let Some(chat) = team.chats.get(place) else {
        return div().into_any_element();
    };
    let messages = chat.messages();
    let in_thread = place.thread.is_some();
    if let Some(at) = i.checked_sub(1 + messages.len()) {
        return team.unsent_row(me, place, chat, at);
    }
    if i > 0 {
        let m = &messages[i - 1];
        let wanted = team.missing_pictures(m);
        let more = chat.history.as_ref().is_some_and(|h| h.more);
        // What comes between the first message of a thread and the replies.
        let under = match (i, messages.len() + chat.unsent.len()) {
            (1, 1) if in_thread => Some("No replies yet"),
            (1, _) if in_thread && more => Some("Newest replies"),
            (1, _) if in_thread => Some("Replies"),
            _ => None,
        };
        let row = div()
            .child(team.message(me, m, (i > 1).then(|| &messages[i - 2]), in_thread))
            .children(under.map(|under| {
                div()
                    .mx_5()
                    .mt_3()
                    .pt_3()
                    .border_t_1()
                    .border_color(rgb(LINE))
                    .text_sm()
                    .text_color(rgb(SOFT))
                    .child(under)
            }))
            .into_any_element();
        if !wanted.is_empty() {
            let me = me.clone();
            cx.defer(move |cx| me.update(cx, |team, cx| team.fetch_pictures(wanted, cx)));
        }
        return row;
    }
    // The line above the first message.
    let line = div()
        .px_5()
        .pt_5()
        .pb_2()
        .text_sm()
        .text_color(rgb(SOFT))
        .flex()
        .gap_3()
        .items_center();
    if let Some(problem) = chat.problem.clone() {
        let (me, place) = (me.clone(), place.clone());
        return line
            .child(look::problem(problem))
            .child(
                Button::new("again")
                    .secondary()
                    .small()
                    .label("Try again")
                    .on_click(move |_, _, cx| {
                        me.update(cx, |team, cx| {
                            team.load(place.clone(), cx);
                            cx.notify();
                        })
                    }),
            )
            .into_any_element();
    }
    if in_thread {
        return match chat.history {
            Some(_) => div().pt_2().into_any_element(),
            None => line.child("Loading the thread").into_any_element(),
        };
    }
    let earlier = chat.history.is_some();
    if let Some(h) = &chat.history
        && !h.more
    {
        let start = match team.channel(&place.channel) {
            Some(c) if messages.is_empty() && c.kind == "dm" => "Nothing was said here yet.",
            Some(c) if c.kind == "channel" => "This is where the channel starts.",
            _ => "This is where your chat starts.",
        };
        return line.child(start).into_any_element();
    }
    if earlier && !chat.loading {
        // Close enough to the top to be drawn, so the next page is needed.
        let (me, place) = (me.clone(), place.clone());
        cx.defer(move |cx| me.update(cx, |team, cx| team.load(place, cx)));
    }
    line.child(if earlier {
        "Loading earlier messages"
    } else {
        "Loading messages"
    })
    .into_any_element()
}

fn local(t: Timestamp) -> jiff::ZonedDateTime {
    t.to_zoned_datetime(TimeZone::system())
}

fn day(t: Timestamp) -> String {
    let (at, now) = (local(t), local(Timestamp::now()));
    if at.date() == now.date() {
        "Today".into()
    } else if at.year() == now.year() {
        at.strftime("%A, %-d %B").to_string()
    } else {
        at.strftime("%A, %-d %B %Y").to_string()
    }
}

/// Whether a message goes under the same name as the one before it.
fn follows(m: &Message, before: Option<&Message>) -> bool {
    before.is_some_and(|b| {
        b.user_id == m.user_id
            && b.bot_id == m.bot_id
            && m.job.is_none()
            && m.action.is_none()
            && m.request.is_none()
            && b.thread.is_none()
            && m.created_at.duration_since(b.created_at).as_secs() < 5 * 60
            && local(b.created_at).date() == local(m.created_at).date()
    })
}

fn bytes(n: i64) -> String {
    match n {
        ..1024 => format!("{n} bytes"),
        1024..1_048_576 => format!("{} KB", (n + 512) / 1024),
        _ => format!("{:.1} MB", n as f64 / 1_048_576.),
    }
}

impl Team {
    fn message(
        &self,
        me: &Entity<Team>,
        m: &Message,
        before: Option<&Message>,
        in_thread: bool,
    ) -> AnyElement {
        let new_day =
            before.is_none_or(|b| local(b.created_at).date() != local(m.created_at).date());
        let follows = follows(m, before);
        let bot = m.bot_id.as_ref().and_then(|id| self.bot(id));
        let person = m.user_id.as_ref().and_then(|id| self.member(id));
        let name = bot
            .map(|b| b.name.clone())
            .or(person.map(|p| p.name.clone()))
            .unwrap_or("Someone who left".into());
        let face = match bot {
            Some(b) => look::bot(&b.name, self.color(b), 36.),
            None => look::person(&name, 36.),
        };
        let time = local(m.created_at).strftime("%-I:%M %p").to_string();
        let soft = || div().text_sm().text_color(rgb(SOFT));
        // Threads are one deep, and a message needs to be sent first.
        let to_thread = (!in_thread && !m.id.is_empty()).then(|| {
            let (me, first) = (me.clone(), m.id.clone());
            move |_: &ClickEvent, _: &mut Window, cx: &mut Cx| {
                me.update(cx, |team, cx| team.go_thread(first.clone(), cx))
            }
        });
        let replies = m.thread.as_ref().filter(|t| t.replies > 0 && !in_thread);
        div()
            .group("message")
            .when(new_day, |d| {
                d.child(
                    div()
                        .pt_5()
                        .pb_1()
                        .flex()
                        .justify_center()
                        .text_sm()
                        .text_color(rgb(SOFT))
                        .child(day(m.created_at)),
                )
            })
            .child(
                div()
                    .relative()
                    .flex()
                    .gap_3()
                    .px_5()
                    .pt(px(if follows { 2. } else { 14. }))
                    .pb(px(2.))
                    .child(
                        div()
                            .w(px(36.))
                            .flex_shrink_0()
                            .when(!follows, |d| d.child(face)),
                    )
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .max_w(px(820.))
                            .when(!follows, |d| {
                                d.child(
                                    div()
                                        .flex()
                                        .items_center()
                                        .gap_2()
                                        .child(
                                            div()
                                                .min_w_0()
                                                .truncate()
                                                .font_weight(FontWeight::SEMIBOLD)
                                                .child(name),
                                        )
                                        .when(m.bot_id.is_some(), |d| {
                                            d.child(
                                                div()
                                                    .px_1p5()
                                                    .rounded(px(6.))
                                                    .bg(rgb(NEST))
                                                    .text_xs()
                                                    .text_color(rgb(SOFT))
                                                    .child("AI"),
                                            )
                                        })
                                        .child(soft().flex_shrink_0().child(time)),
                                )
                            })
                            .child(self.body(m))
                            .children(m.files.iter().map(|f| self.file(me, f)))
                            .children(m.notes.iter().map(|n| {
                                let place = match n.level.as_str() {
                                    "team" => "team memory",
                                    "channel" => "this channel's memory",
                                    "bot" => "its own memory",
                                    _ => "your private memory",
                                };
                                soft().mt_1().child(format!("Saved to {place}: {}", n.text))
                            }))
                            .children(replies.zip(to_thread.clone()).map(|(t, open)| {
                                let label = match t.replies {
                                    1 => "1 reply".into(),
                                    n => format!("{n} replies"),
                                };
                                div().mt_1().flex().child(
                                    Button::new(ElementId::Name(
                                        format!("replies-{}", m.id).into(),
                                    ))
                                    .secondary()
                                    .small()
                                    .icon(Icons::MessageSquareReply)
                                    .label(label)
                                    .on_click(open),
                                )
                            })),
                    )
                    .children(to_thread.map(|open| {
                        div()
                            .absolute()
                            .top(px(if follows { -6. } else { 8. }))
                            .right(px(20.))
                            .invisible()
                            .group_hover("message", |s| s.visible())
                            .child(
                                Button::new(ElementId::Name(format!("reply-{}", m.id).into()))
                                    .secondary()
                                    .small()
                                    .icon(Icons::MessageSquareReply)
                                    .tooltip("Reply in a thread")
                                    .accessibility_label("Reply in a thread")
                                    .on_click(open),
                            )
                    })),
            )
            .into_any_element()
    }

    fn body(&self, m: &Message) -> AnyElement {
        let partial = self.partials.get(&m.id);
        if let Some(a) = &m.action {
            let (said, color) = match a.status.as_str() {
                "waiting" => ("Waiting for a yes, which you can give in the browser", YOLK),
                "approved" | "running" => ("Working", LEAF),
                "done" => ("Done", LEAF),
                "failed" => ("Didn't work", ALARM),
                "declined" => ("Declined", SOFT),
                _ => ("", SOFT),
            };
            return card(said, color, &a.source, &a.title, None::<Div>);
        }
        if let Some(j) = &m.job {
            let (said, color) = match j.status.as_str() {
                "proposed" => ("Waiting for a yes, which you can give in the browser", YOLK),
                "queued" => ("Waiting for the computer", SOFT),
                "running" => ("Working", LEAF),
                "done" => ("Finished", LEAF),
                "failed" => ("Didn't finish", ALARM),
                "stopped" => ("Stopped", SOFT),
                _ => ("", SOFT),
            };
            let end = (!j.summary.is_empty()).then(|| text::view(&m.id, &j.summary));
            return card(said, color, &j.repo, &j.task, end);
        }
        if let Some(r) = &m.request {
            let (said, color) = match r.status.as_str() {
                "working" => ("Working on it", LEAF),
                "question" => ("Asked a question back", SOFT),
                "done" => ("Answered", LEAF),
                "declined" => ("Declined", SOFT),
                "failed" => ("Didn't work", ALARM),
                "stopped" => ("Stopped", SOFT),
                _ => ("", SOFT),
            };
            let name = |id: &str| {
                self.bot(id)
                    .map_or("a teammate".into(), |b| b.name.to_string())
            };
            let who = format!("{} asked {}", name(&r.from_bot), name(&r.to_bot));
            let answer = match partial {
                Some(partial) if r.status == "working" => partial,
                _ => &r.answer,
            };
            let end = (!answer.is_empty()).then(|| text::view(&m.id, answer));
            return card(said, color, &who, &r.goal, end);
        }
        if m.status == "working" {
            return match partial {
                Some(partial) => text::view(&m.id, partial).into_any_element(),
                None => div()
                    .id("writing")
                    .role(Aria::Status)
                    .aria_label("Writing an answer")
                    .text_color(rgb(SOFT))
                    .child("Writing an answer")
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
}

/// Something a teammate does or wants to do. Its buttons come later.
fn card(
    said: &'static str,
    color: u32,
    who: &str,
    what: &str,
    end: Option<impl IntoElement>,
) -> AnyElement {
    div()
        .mt_1()
        .max_w(px(680.))
        .p_3()
        .rounded(px(14.))
        .border_1()
        .border_color(rgb(LINE))
        .bg(rgb(RAISED))
        .child(
            div()
                .flex()
                .flex_wrap()
                .gap_x_2()
                .text_sm()
                .child(
                    div()
                        .font_weight(FontWeight::SEMIBOLD)
                        .text_color(rgb(color))
                        .child(said),
                )
                .child(div().text_color(rgb(SOFT)).child(who.to_string())),
        )
        .child(
            div()
                .mt_1()
                .font_weight(FontWeight::MEDIUM)
                .child(what.to_string()),
        )
        .children(end.map(|e| div().mt_2().child(e)))
        .into_any_element()
}

#[cfg(test)]
mod tests {
    // Not everything from above, because GPUI brings its own #[test].
    use super::{bytes, doing, follows, pause};
    use crate::types::{Action, Message, Thread};
    use jiff::{Timestamp, ToSpan, tz::TimeZone};

    fn at(minutes: i64) -> Message {
        // Noon, so a few minutes never cross into another day.
        let noon = jiff::civil::date(2026, 12, 30)
            .at(12, 0, 0, 0)
            .to_zoned_datetime(TimeZone::system())
            .unwrap()
            .timestamp();
        Message {
            user_id: Some("u".into()),
            created_at: noon + minutes.minutes(),
            ..Default::default()
        }
    }

    #[test]
    fn groups_messages_by_the_same_person() {
        let first = at(0);
        assert!(follows(&at(4), Some(&first)));
        assert!(!follows(&at(5), Some(&first)));
        assert!(!follows(&first, None));
        let other = Message {
            user_id: Some("v".into()),
            ..at(1)
        };
        assert!(!follows(&other, Some(&first)));
        let threaded = Message {
            thread: Some(Thread { replies: 1 }),
            ..at(0)
        };
        assert!(!follows(&at(1), Some(&threaded)));
    }

    #[test]
    fn knows_who_is_busy() {
        let old = Timestamp::UNIX_EPOCH;
        let m = Message {
            bot_id: Some("b".into()),
            status: "working".into(),
            ..at(0)
        };
        assert_eq!(doing(&m, old), Some(("b", false)));
        let asks = Message {
            action: Some(Action {
                status: "waiting".into(),
                ..Default::default()
            }),
            status: "done".into(),
            ..m.clone()
        };
        assert_eq!(doing(&asks, old), Some(("b", true)));
        assert_eq!(doing(&asks, asks.created_at), None, "too old to approve");
        let idle = Message {
            status: "done".into(),
            ..m
        };
        assert_eq!(doing(&idle, old), None);
    }

    #[test]
    fn tries_again_soon_and_then_less_often() {
        assert_eq!(pause(0, 0.).as_millis(), 350);
        assert_eq!(pause(0, 1.).as_millis(), 650);
        assert!(pause(3, 0.5) > pause(2, 0.5));
        assert!(pause(1000, 1.).as_millis() <= 19_500);
    }

    #[test]
    fn sizes() {
        assert_eq!(bytes(12), "12 bytes");
        assert_eq!(bytes(1536), "2 KB");
        assert_eq!(bytes(3 * 1024 * 1024), "3.0 MB");
    }
}
