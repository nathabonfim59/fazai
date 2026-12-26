//! Speaks lines for fazai with a local model.
//!
//!     fazai-voice [--wav <file>] <model folder>
//!
//! It reads one JSON object per line and answers the same way:
//!
//!     {"op":"speak","id":1,"text":"Opening Files","speed":100,"volume":80}
//!     {"op":"stop","id":1}
//!     {"op":"quit"}
//!
//!     {"event":"ready"}
//!     {"event":"started","id":1}
//!     {"event":"done","id":1}      or "stopped", or "error" with a code and a detail
//!
//! Every speak gets exactly one last event, and by then nothing of it can be heard any more. A stop
//! for a line that has ended already gets no answer of its own. The program ends when its input
//! does, whatever it is doing, so it can't outlive fazai.

// Without them the model needs twice the time. They are set in .cargo/config.toml, which cargo reads
// only when it runs in this folder or gets the flags another way.
#[cfg(all(
    target_arch = "x86_64",
    not(all(target_feature = "avx2", target_feature = "fma"))
))]
compile_error!("build fazai-voice from its own folder: `make voice`");

mod cache;
mod dsp;
mod player;

use cache::Cache;
use dsp::Stretch;
use player::{Player, Progress};
use ptts::checkpoint::{Checkpoint, ResolveOptions};
use ptts::preprocess::Lang;
use ptts::synth::{DeviceKind, Quant, Synth};
use serde::{Deserialize, Serialize};
use std::io::{BufRead, Read, Write};
use std::path::PathBuf;
use std::sync::mpsc::{channel, Sender};
use std::sync::{Arc, Mutex, MutexGuard};
use std::time::Duration;

const CACHE_BYTES: usize = 4 << 20;
/// The longest request line. fazai sends one line of text at a time.
const MAX_REQUEST: u64 = 64 << 10;
/// Sound that must be ready before a line starts, so that a busy processor doesn't tear it. The
/// model makes it in about 20 ms.
const HEAD_START: Duration = Duration::from_millis(160);

#[derive(Deserialize)]
#[serde(tag = "op", rename_all = "lowercase")]
enum Request {
    Speak(Line),
    Stop { id: u64 },
    Quit,
}

#[derive(Deserialize)]
struct Line {
    id: u64,
    text: String,
    speed: u32,
    volume: u32,
}

#[derive(Serialize)]
#[serde(tag = "event", rename_all = "lowercase")]
enum Event<'a> {
    Ready,
    Started {
        id: u64,
    },
    Done {
        id: u64,
    },
    Stopped {
        id: u64,
    },
    /// id 0 is the program itself, which then ends.
    Error {
        id: u64,
        code: &'a str,
        detail: &'a str,
    },
}

fn send(event: Event) {
    let mut line = serde_json::to_string(&event).expect("events are plain");
    line.push('\n');
    let mut out = std::io::stdout().lock();
    if out
        .write_all(line.as_bytes())
        .and_then(|()| out.flush())
        .is_err()
    {
        // Nobody listens any more.
        exit(0);
    }
}

/// Ends without exit handlers: those of the sound libraries would race with the playing thread.
fn exit(code: i32) -> ! {
    #[cfg(unix)]
    // SAFETY: _exit takes no pointers and doesn't return.
    unsafe {
        libc::_exit(code)
    }
    #[cfg(not(unix))]
    std::process::exit(code)
}

fn fail(code: &str, detail: &str) -> ! {
    send(Event::Error {
        id: 0,
        code,
        detail,
    });
    exit(1)
}

/// The line being spoken. Whoever takes it out of the slot silences it and sends its last event,
/// so there is only ever one.
struct Current {
    id: u64,
    player: Option<Player>,
}

type Slot = Arc<Mutex<Option<Current>>>;

fn lock(slot: &Slot) -> MutexGuard<'_, Option<Current>> {
    slot.lock().unwrap_or_else(|e| e.into_inner())
}

fn take(slot: &Slot, id: u64) -> Option<Current> {
    lock(slot).take_if(|c| c.id == id)
}

/// Runs f on the line if nobody has ended it yet.
fn with<T>(slot: &Slot, id: u64, f: impl FnOnce(&mut Current) -> T) -> Option<T> {
    lock(slot).as_mut().filter(|c| c.id == id).map(f)
}

fn main() {
    let (model, wav) = arguments().unwrap_or_else(|| {
        eprintln!("usage: fazai-voice [--wav <file>] <model folder>");
        std::process::exit(2)
    });
    // One thread: more use up to twice the processor time for little gain. Set before any thread
    // starts, since the model reads it once.
    std::env::set_var("RAYON_NUM_THREADS", "1");
    let slot = Slot::default();
    let (lines, work) = channel();
    let reader = slot.clone();
    // From the start, so that a closed input ends the program while the model still loads.
    std::thread::spawn(move || read(&reader, &lines));

    let synth = load(&model).unwrap_or_else(|e| fail("model", &e.to_string()));
    send(Event::Ready);
    let mut voice = Voice {
        synth,
        cache: Cache::new(CACHE_BYTES),
        wav,
    };
    for line in work {
        let result = voice.speak(&slot, &line);
        let last = match &result {
            Ok(()) => Event::Done { id: line.id },
            Err((code, detail)) => Event::Error {
                id: line.id,
                code,
                detail,
            },
        };
        if let Some(current) = take(&slot, line.id) {
            // Nothing is left to silence after a whole line, but a failed one may have begun.
            if let (Some(player), Event::Error { .. }) = (current.player, &last) {
                player.silence();
            }
            send(last);
        }
    }
}

fn arguments() -> Option<(PathBuf, Option<PathBuf>)> {
    let mut args = std::env::args_os().skip(1);
    let first = args.next()?;
    let (wav, model) = if first == "--wav" {
        (Some(args.next()?.into()), args.next()?)
    } else {
        (None, first)
    };
    args.next().is_none().then(|| (model.into(), wav))
}

/// Loads the model and says one word to nobody: the first line is slower than the others.
fn load(model: &PathBuf) -> ptts::Result<Synth> {
    let checkpoint = Checkpoint::resolve(
        model,
        ResolveOptions {
            quant: Quant::Q80,
            weights: None,
        },
    )?;
    let mut synth = checkpoint
        .builder(Lang::En)
        .device(DeviceKind::Cpu)
        .build()?;
    checkpoint.register_voices(&mut synth);
    synth.say("Ready.")?;
    Ok(synth)
}

fn read(slot: &Slot, lines: &Sender<Line>) {
    let mut input = std::io::stdin().lock();
    loop {
        let mut request = String::new();
        match input.by_ref().take(MAX_REQUEST).read_line(&mut request) {
            Ok(0) => exit(0),
            Ok(_) if request.ends_with('\n') => {}
            _ => fail("request", "a request is cut off, too long or not text"),
        }
        match serde_json::from_str(&request) {
            Ok(Request::Speak(line)) => {
                let mut current = lock(slot);
                if current.is_some() {
                    drop(current);
                    send(Event::Error {
                        id: line.id,
                        code: "busy",
                        detail: "",
                    });
                    continue;
                }
                *current = Some(Current {
                    id: line.id,
                    player: None,
                });
                drop(current);
                let _ = lines.send(line);
            }
            Ok(Request::Stop { id }) => {
                // Done here and not where the line is made, which can be busy for a while.
                if let Some(current) = take(slot, id) {
                    if let Some(player) = current.player {
                        player.silence();
                    }
                    send(Event::Stopped { id });
                }
            }
            Ok(Request::Quit) => exit(0),
            // The request isn't repeated: it can hold what is on the screen.
            Err(_) => fail("request", "a request isn't one fazai-voice knows"),
        }
    }
}

struct Voice {
    synth: Synth,
    cache: Cache,
    wav: Option<PathBuf>,
}

type Failure = (&'static str, String);

impl Voice {
    /// Speaks a line to its end. It also returns early, with Ok, when the line was stopped.
    fn speak(&mut self, slot: &Slot, line: &Line) -> Result<(), Failure> {
        let rate = self.synth.sample_rate();
        let mut out = Output {
            slot,
            id: line.id,
            rate,
            volume: line.volume.min(100) as f32 / 100.0,
            stretch: Stretch::new(line.speed.clamp(50, 200) as f64 / 100.0, rate),
            waiting: vec![],
            begun: false,
            file: self.wav.is_some(),
        };
        if let Some(pcm) = self.cache.get(&line.text) {
            if !out.push(&pcm)? {
                return Ok(());
            }
        } else {
            let mut all = vec![];
            for pcm in self.synth.stream(&line.text).map_err(unspeakable)? {
                let pcm = pcm.map_err(unspeakable)?;
                if !out.push(&pcm)? {
                    return Ok(());
                }
                all.extend(pcm);
            }
            self.cache.put(&line.text, &all);
        }
        out.finish()?;
        if let Some(path) = &self.wav {
            // A stopped line leaves no file.
            return with(slot, line.id, |_| {
                ptts::wav::write_wav_file(path, &out.waiting, rate)
            })
            .unwrap_or(Ok(()))
            .map_err(|e| ("file", e.to_string()));
        }
        loop {
            match with(slot, line.id, |c| c.player.as_ref().map(Player::progress)).flatten() {
                Some(Progress::Playing) => std::thread::sleep(Duration::from_millis(5)),
                Some(Progress::Lost) => return Err(("output", "the output stopped".into())),
                Some(Progress::Ended) | None => return Ok(()),
            }
        }
    }
}

fn unspeakable(e: ptts::Error) -> Failure {
    ("speech", e.to_string())
}

struct Output<'a> {
    slot: &'a Slot,
    id: u64,
    rate: u32,
    volume: f32,
    stretch: Stretch,
    /// What was made before the sound began; with a file, all of it.
    waiting: Vec<f32>,
    begun: bool,
    file: bool,
}

impl Output<'_> {
    /// False once the line was stopped.
    fn push(&mut self, pcm: &[f32]) -> Result<bool, Failure> {
        let pcm = self.stretch.push(pcm);
        self.add(pcm);
        let enough = self.waiting.len() as f64 >= HEAD_START.as_secs_f64() * self.rate as f64;
        if enough && !self.begun {
            self.begin()?;
        }
        Ok(with(self.slot, self.id, |_| ()).is_some())
    }

    fn finish(&mut self) -> Result<(), Failure> {
        let rest = self.stretch.finish();
        self.add(rest);
        if !self.begun {
            self.begin()?;
        }
        with(self.slot, self.id, |c| {
            c.player.as_ref().map(Player::finish)
        });
        Ok(())
    }

    fn add(&mut self, mut pcm: Vec<f32>) {
        for s in &mut pcm {
            *s *= self.volume;
        }
        if self.begun && !self.file {
            with(self.slot, self.id, |c| {
                c.player.as_ref().map(|p| p.push(&pcm))
            });
        } else {
            self.waiting.extend(pcm);
        }
    }

    fn begin(&mut self) -> Result<(), Failure> {
        self.begun = true;
        if !self.file {
            // Opening the output takes a while, so a stop must be able to come in between. Playing
            // starts with the slot held: after a stop took the line out, it can't start any more.
            let player = Player::open(self.rate).map_err(|e| ("output", e))?;
            player.push(&std::mem::take(&mut self.waiting));
            with(self.slot, self.id, |c| {
                player.play().map(|()| c.player = Some(player))
            })
            .unwrap_or(Ok(()))
            .map_err(|e| ("output", e))?;
        }
        with(self.slot, self.id, |c| send(Event::Started { id: c.id }));
        Ok(())
    }
}
