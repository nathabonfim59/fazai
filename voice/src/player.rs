//! Plays one line on the default output, or collects it for a file.

use crate::dsp::Resample;
use cpal::traits::{DeviceTrait, HostTrait, StreamTrait};
use cpal::{FromSample, SampleFormat, SizedSample};
use std::collections::VecDeque;
use std::sync::{Arc, Mutex, MutexGuard};
use std::time::{Duration, Instant};

/// What the system still plays after the stream is gone: the mixer has taken its next period
/// already. The sound card's own delay is added when the system tells it.
const MIXER: Duration = Duration::from_millis(30);
/// No real output is slower than this, so a larger number is a mistake of the driver.
const SLOWEST: Duration = Duration::from_millis(500);
/// How long an output may ask for nothing before it counts as broken.
const STUCK: Duration = Duration::from_secs(3);

/// cpal has this call in the cleanup of every stream, for recordings of what the computer plays, which
/// fazai-voice never makes. macOS has the function only since 14.2, and an older one wouldn't start a
/// program that asks for it. The program's own comes first.
#[cfg(target_os = "macos")]
#[no_mangle]
#[allow(non_snake_case)]
extern "C" fn AudioHardwareDestroyProcessTap(_tap: u32) -> i32 {
    0
}

#[derive(Default)]
struct Queue {
    samples: VecDeque<f32>,
    complete: bool,
    /// When the last sample has left the speaker.
    ends: Option<Instant>,
    asked: Option<Instant>,
    /// The time from the mixer to the speaker.
    delay: Duration,
    lost: bool,
}

fn lock(queue: &Mutex<Queue>) -> MutexGuard<'_, Queue> {
    queue.lock().unwrap_or_else(|e| e.into_inner())
}

/// The sound of one line on its way out.
pub struct Player {
    queue: Arc<Mutex<Queue>>,
    stream: cpal::Stream,
    resample: Mutex<Resample>,
    opened: Instant,
}

pub enum Progress {
    Playing,
    Ended,
    Lost,
}

impl Player {
    /// Opens the default output. Nothing plays before `play`.
    pub fn open(rate: u32) -> Result<Self, String> {
        let device = cpal::default_host()
            .default_output_device()
            .ok_or("there is no output device")?;
        let config = device.default_output_config().map_err(|e| e.to_string())?;
        let queue = Arc::new(Mutex::new(Queue::default()));
        let format = config.sample_format();
        let config = config.config();
        let stream = match format {
            SampleFormat::F32 => build::<f32>(&device, config, &queue),
            SampleFormat::F64 => build::<f64>(&device, config, &queue),
            SampleFormat::I8 => build::<i8>(&device, config, &queue),
            SampleFormat::I16 => build::<i16>(&device, config, &queue),
            SampleFormat::I24 => build::<cpal::I24>(&device, config, &queue),
            SampleFormat::I32 => build::<i32>(&device, config, &queue),
            SampleFormat::U8 => build::<u8>(&device, config, &queue),
            SampleFormat::U16 => build::<u16>(&device, config, &queue),
            other => return Err(format!("the output wants {other} samples")),
        }
        .map_err(|e| e.to_string())?;
        Ok(Self {
            queue,
            stream,
            resample: Mutex::new(Resample::new(rate, config.sample_rate)),
            opened: Instant::now(),
        })
    }

    pub fn play(&self) -> Result<(), String> {
        self.stream.play().map_err(|e| e.to_string())
    }

    pub fn push(&self, pcm: &[f32]) {
        let pcm = self
            .resample
            .lock()
            .unwrap_or_else(|e| e.into_inner())
            .push(pcm);
        lock(&self.queue).samples.extend(pcm);
    }

    /// Says that the line is complete.
    pub fn finish(&self) {
        let rest = self
            .resample
            .lock()
            .unwrap_or_else(|e| e.into_inner())
            .finish();
        let mut q = lock(&self.queue);
        q.samples.extend(rest);
        q.complete = true;
    }

    pub fn progress(&self) -> Progress {
        let q = lock(&self.queue);
        if q.lost || q.asked.unwrap_or(self.opened).elapsed() > STUCK {
            return Progress::Lost;
        }
        match q.ends {
            Some(at) if at <= Instant::now() => Progress::Ended,
            _ => Progress::Playing,
        }
    }

    /// Ends the sound at once, and returns when the last of it has left the speaker.
    pub fn silence(self) {
        // Closing the stream throws away what it still holds, on every system.
        drop(self.stream);
        let delay = lock(&self.queue).delay;
        std::thread::sleep(MIXER + delay);
    }
}

fn build<T: SizedSample + FromSample<f32>>(
    device: &cpal::Device,
    config: cpal::StreamConfig,
    queue: &Arc<Mutex<Queue>>,
) -> Result<cpal::Stream, cpal::Error> {
    let (fill, fail) = (queue.clone(), queue.clone());
    let channels = config.channels as usize;
    device.build_output_stream::<T, _, _>(
        config,
        move |data, info| {
            let t = info.timestamp();
            let ahead = t.playback.saturating_duration_since(t.callback);
            let frames = data.len() / channels;
            let period = Duration::from_secs_f64(frames as f64 / config.sample_rate as f64);
            let mut q = lock(&fill);
            let now = Instant::now();
            q.asked = Some(now);
            // `ahead` includes what waits in the stream itself, which is one period of its two.
            q.delay = ahead.saturating_sub(period).min(SLOWEST);
            for frame in data.chunks_mut(channels) {
                let s = q.samples.pop_front().unwrap_or(0.0);
                frame.fill(T::from_sample(s));
            }
            if q.complete && q.samples.is_empty() && q.ends.is_none() {
                q.ends = Some(now + ahead.min(SLOWEST) + period);
            }
        },
        move |e| {
            use cpal::ErrorKind::*;
            // The others, such as a late buffer or a new default device, don't end the sound.
            if matches!(
                e.kind(),
                DeviceNotAvailable | HostUnavailable | StreamInvalidated
            ) {
                lock(&fail).lost = true;
            }
        },
        None,
    )
}
