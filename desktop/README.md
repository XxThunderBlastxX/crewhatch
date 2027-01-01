# Desktop app trial

This isn't the desktop app yet. It is one screen that checks whether GPUI, the Rust toolkit we picked, can do what a chat app needs.

```sh
cd desktop
cargo run --release                                # open the trial channel
TRIAL=scroll cargo run --release                   # measure scrolling, then quit
TRIAL=hindi cargo run --release --features drive   # compose a Hindi word
```

`trial.txt` is what the typing check types, and says how to run it. GitHub runs it on Windows whenever this folder changes.

`rust-toolchain.toml` pins the Rust version for this folder only. `rustup` downloads it the first time. Keep the window in front while measuring, because macOS stops drawing when a window is hidden or the screen is locked.

## Result, 1 January 2027

GPUI passed, so the real screens can be built with it.

GPUI 0.3.0 with GPUI Kit 1.2.0. The scrolling numbers come from four 24-second runs on the Mac.

| Check | Mac (M2 Pro) | Linux | Windows |
| --- | --- | --- | --- |
| 10,000 messages scroll while a teammate writes | Passed. 117 to 119 frames a second on a 120 Hz screen, with 4 to 11 of about 2,800 frames slower than 16.7 ms | Not measured, no graphics card | Works, at about 29 frames a second with no graphics card |
| English, Hindi, mentions, copy and paste | Passed | Passed, composing not tried | Passed, composing not tried |
| The same screen opens | Passed | Passed on Debian 13. Blank on Debian 12 | Passed on Windows Server 2025 |

- **Pauses:** each run paused for up to 0.1 seconds, and in the two runs that recorded when, that was as the window opened. One run also paused for 1.3 seconds. It didn't happen again and the cause isn't known.
- **Hindi** was typed by a script, and composed step by step through the same calls an input method makes. Nobody has typed it on a real Hindi keyboard yet.
- **Linux** ran in a container on a virtual screen, drawn by the processor. Debian 12's software graphics driver (Mesa 22) gave a blank window and Debian 13's (Mesa 25) didn't. A real computer with an older driver still needs a try.
- **Windows** ran on a GitHub machine. Its speed on a real PC isn't known.
- **A pasted mention turns into plain text.** The app will have to turn it back into a mention.
- **Size:** the Mac program is 23 MB and used about 120 MB of memory while scrolling. A first build takes under two minutes and about 1.4 GB of disk.
