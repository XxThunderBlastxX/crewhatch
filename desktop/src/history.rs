//! The loaded part of one chat or thread, oldest first, and how new messages
//! join it. A thread is its first message and the replies.
use crate::types::{Message, Page};

pub struct History {
    /// The first message, when this is a thread.
    thread: Option<String>,
    pub messages: Vec<Message>,
    /// The server has messages from before the first one here.
    pub more: bool,
    /// The newest change seen, to ask for what was missed.
    pub last_rev: i64,
}

#[derive(Debug, PartialEq)]
pub enum Change {
    Added(usize),
    Changed(usize),
}

impl History {
    pub fn new(page: Page, thread: Option<String>) -> Self {
        let mut h = Self {
            thread,
            messages: vec![],
            more: page.more,
            last_rev: page.last_rev,
        };
        h.messages = page.messages.into_iter().filter(|m| h.has(m)).collect();
        h.messages.sort_by_key(|m| m.seq);
        h
    }

    fn has(&self, m: &Message) -> bool {
        match &self.thread {
            None => m.thread_id.is_none(),
            Some(first) => m.id == *first || m.thread_id.as_ref() == Some(first),
        }
    }

    /// Takes a new or changed message and says where it went.
    pub fn take(&mut self, m: &Message) -> Option<Change> {
        self.last_rev = self.last_rev.max(m.rev);
        if !self.has(m) {
            return None;
        }
        // The first message of a thread always comes along, so what isn't
        // loaded comes after it.
        let start = self.thread.is_some() as usize;
        match self.messages.binary_search_by_key(&m.seq, |o| o.seq) {
            // The same message can come twice, and not always in order.
            Ok(at) if self.messages[at].rev > m.rev => None,
            Ok(at) => {
                self.messages[at] = m.clone();
                Some(Change::Changed(at))
            }
            // From a part of the history that isn't loaded yet.
            Err(at) if self.more && at <= start => None,
            Err(at) => {
                self.messages.insert(at, m.clone());
                Some(Change::Added(at))
            }
        }
    }

    /// Puts an older page in front and returns how many messages it added.
    pub fn older(&mut self, page: Page) -> usize {
        let first = self.messages.first().map_or(i64::MAX, |m| m.seq);
        let mut old: Vec<_> = page
            .messages
            .into_iter()
            .filter(|m| self.has(m) && m.seq < first)
            .collect();
        old.sort_by_key(|m| m.seq);
        // A page that brings nothing would be asked for again for ever.
        self.more = page.more && !old.is_empty();
        let n = old.len();
        self.messages.splice(0..0, old);
        n
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn m(seq: i64, rev: i64) -> Message {
        Message {
            id: seq.to_string(),
            seq,
            rev,
            ..Default::default()
        }
    }
    fn page(list: &[(i64, i64)], more: bool) -> Page {
        Page {
            messages: list.iter().map(|x| m(x.0, x.1)).collect(),
            more,
            last_rev: list.iter().map(|x| x.1).max().unwrap_or(0),
        }
    }
    fn seqs(h: &History) -> Vec<i64> {
        h.messages.iter().map(|m| m.seq).collect()
    }

    #[test]
    fn adds_in_order_and_keeps_the_newest() {
        let mut h = History::new(page(&[(10, 1), (12, 2)], false), None);
        assert_eq!(h.take(&m(13, 3)), Some(Change::Added(2)));
        assert_eq!(h.take(&m(11, 4)), Some(Change::Added(1)));
        assert_eq!(h.take(&m(12, 6)), Some(Change::Changed(2)));
        assert_eq!(h.take(&m(12, 5)), None, "an older version came late");
        assert_eq!(h.messages[2].rev, 6);
        assert_eq!(seqs(&h), [10, 11, 12, 13]);
        assert_eq!(h.last_rev, 6);
    }

    #[test]
    fn leaves_out_replies_and_history_not_loaded() {
        let mut h = History::new(page(&[(10, 1)], true), None);
        assert_eq!(h.take(&m(4, 7)), None);
        let reply = Message {
            thread_id: Some("10".into()),
            ..m(11, 8)
        };
        assert_eq!(h.take(&reply), None);
        assert_eq!(h.last_rev, 8, "still counted, so it isn't asked for again");
        assert_eq!(seqs(&h), [10]);
    }

    #[test]
    fn older_pages_go_in_front() {
        let mut h = History::new(page(&[(10, 1)], true), None);
        assert_eq!(h.older(page(&[(8, 1), (9, 1), (10, 1)], true)), 2);
        assert_eq!(seqs(&h), [8, 9, 10]);
        assert!(h.more);
        assert_eq!(h.older(page(&[], true)), 0);
        assert!(!h.more);
        assert_eq!(h.take(&m(3, 9)), Some(Change::Added(0)));
    }

    #[test]
    fn a_thread_takes_its_first_message_and_replies() {
        let reply = |seq, rev, to: &str| Message {
            thread_id: Some(to.into()),
            ..m(seq, rev)
        };
        let all = Page {
            messages: vec![m(10, 1), reply(20, 2, "10")],
            more: true,
            last_rev: 2,
        };
        let mut h = History::new(all, Some("10".into()));
        assert_eq!(h.take(&reply(21, 3, "10")), Some(Change::Added(2)));
        assert_eq!(h.take(&reply(22, 4, "11")), None, "another thread");
        assert_eq!(h.take(&m(23, 5)), None, "not a reply");
        assert_eq!(h.take(&m(10, 6)), Some(Change::Changed(0)));
        assert_eq!(h.take(&reply(15, 7, "10")), None, "not loaded");
        assert_eq!(seqs(&h), [10, 20, 21]);
    }

    #[test]
    fn an_empty_chat_takes_its_first_message() {
        let mut h = History::new(page(&[], false), None);
        assert_eq!(h.take(&m(1, 1)), Some(Change::Added(0)));
    }
}
