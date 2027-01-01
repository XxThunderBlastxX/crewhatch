//! The loaded part of one chat, oldest first, and how new messages join it.
use crate::types::{Message, Page};

pub struct History {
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
    pub fn new(page: Page) -> Self {
        let mut h = Self {
            messages: vec![],
            more: page.more,
            last_rev: page.last_rev,
        };
        h.messages = page
            .messages
            .into_iter()
            .filter(|m| m.thread_id.is_none())
            .collect();
        h.messages.sort_by_key(|m| m.seq);
        h
    }

    /// Takes a new or changed message and says where it went.
    pub fn take(&mut self, m: &Message) -> Option<Change> {
        self.last_rev = self.last_rev.max(m.rev);
        if m.thread_id.is_some() {
            return None;
        }
        match self.messages.binary_search_by_key(&m.seq, |o| o.seq) {
            // The same message can come twice, and not always in order.
            Ok(at) if self.messages[at].rev > m.rev => None,
            Ok(at) => {
                self.messages[at] = m.clone();
                Some(Change::Changed(at))
            }
            // From a part of the history that isn't loaded yet.
            Err(0) if self.more => None,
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
            .filter(|m| m.thread_id.is_none() && m.seq < first)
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
        let mut h = History::new(page(&[(10, 1), (12, 2)], false));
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
        let mut h = History::new(page(&[(10, 1)], true));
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
        let mut h = History::new(page(&[(10, 1)], true));
        assert_eq!(h.older(page(&[(8, 1), (9, 1), (10, 1)], true)), 2);
        assert_eq!(seqs(&h), [8, 9, 10]);
        assert!(h.more);
        assert_eq!(h.older(page(&[], true)), 0);
        assert!(!h.more);
        assert_eq!(h.take(&m(3, 9)), Some(Change::Added(0)));
    }

    #[test]
    fn an_empty_chat_takes_its_first_message() {
        let mut h = History::new(page(&[], false));
        assert_eq!(h.take(&m(1, 1)), Some(Change::Added(0)));
    }
}
