//! Speed and sample rate. Both work on a stream, so a line can start before it is complete.

use std::f32::consts::PI;

/// Changes the speed without changing the pitch (WSOLA): it copies short windows of the voice at
/// another pace, each moved a little to where it continues the one before it best. The model has no
/// speed setting of its own that can change from line to line.
pub struct Stretch {
    speed: f64,
    hop: usize,
    seek: usize,
    fade: Vec<f32>,
    input: Vec<f32>,
    /// How many samples were already cut from the front of `input`.
    base: usize,
    windows: usize,
    /// Where the sound that follows the last window starts.
    follow: usize,
}

impl Stretch {
    pub fn new(speed: f64, rate: u32) -> Self {
        let hop = rate as usize * 15 / 1000;
        Self {
            speed,
            hop,
            seek: rate as usize / 100,
            fade: (0..hop)
                .map(|i| 0.5 - 0.5 * (PI * (i as f32 + 0.5) / hop as f32).cos())
                .collect(),
            input: vec![],
            base: 0,
            windows: 0,
            follow: 0,
        }
    }

    pub fn push(&mut self, pcm: &[f32]) -> Vec<f32> {
        if self.speed == 1.0 {
            return pcm.to_vec();
        }
        self.input.extend_from_slice(pcm);
        let mut out = vec![];
        self.run(&mut out);
        out
    }

    /// The rest, once no more input comes.
    pub fn finish(&mut self) -> Vec<f32> {
        if self.speed == 1.0 {
            return vec![];
        }
        let end = self.base + self.input.len();
        let wanted = (end as f64 / self.speed) as usize;
        // Silence after the end lets the last windows be whole; it is cut off again below.
        let tail = 4 * (self.hop + self.seek) + (self.hop as f64 * self.speed) as usize;
        self.input.resize(self.input.len() + tail, 0.0);
        let made = self.windows * self.hop;
        let mut out = vec![];
        self.run(&mut out);
        out.truncate(wanted.saturating_sub(made));
        out
    }

    fn run(&mut self, out: &mut Vec<f32>) {
        loop {
            let end = self.base + self.input.len();
            let target = (self.windows as f64 * self.hop as f64 * self.speed) as usize;
            let (low, high) = (target.saturating_sub(self.seek), target + self.seek);
            if high.max(self.follow) + self.hop > end {
                return;
            }
            let follow = &self.input[self.follow - self.base..][..self.hop];
            let start = if self.windows == 0 {
                0
            } else {
                self.best(follow, low.max(self.base), high)
            };
            let next = &self.input[start - self.base..][..self.hop];
            out.extend(
                (0..self.hop).map(|i| follow[i] * (1.0 - self.fade[i]) + next[i] * self.fade[i]),
            );
            self.windows += 1;
            self.follow = start + self.hop;
            let target = (self.windows as f64 * self.hop as f64 * self.speed) as usize;
            let keep = self.follow.min(target.saturating_sub(self.seek));
            if keep > self.base {
                self.input.drain(..keep - self.base);
                self.base = keep;
            }
        }
    }

    /// The start between low and high whose sound is most like `like`.
    fn best(&self, like: &[f32], low: usize, high: usize) -> usize {
        let mut best = (f32::MIN, low);
        for start in low..=high {
            let at = &self.input[start - self.base..][..self.hop];
            let (mut dot, mut power) = (0.0, 1e-6);
            for i in (0..self.hop).step_by(2) {
                dot += at[i] * like[i];
                power += at[i] * at[i];
            }
            let score = dot / f32::sqrt(power);
            if score > best.0 {
                best = (score, start);
            }
        }
        best.1
    }
}

/// Turns the model's sample rate into the sound card's.
pub struct Resample {
    /// Input samples per output sample.
    step: f64,
    /// Below 1 when the output is slower: it then cuts what the output can't carry.
    cutoff: f64,
    input: Vec<f32>,
    pos: f64,
    left: f64,
}

/// Input samples on each side of an output sample.
const SIDE: usize = 16;

impl Resample {
    pub fn new(from: u32, to: u32) -> Self {
        Self {
            step: from as f64 / to as f64,
            cutoff: (to as f64 / from as f64).min(1.0),
            input: vec![0.0; SIDE],
            pos: SIDE as f64,
            left: 0.0,
        }
    }

    pub fn push(&mut self, pcm: &[f32]) -> Vec<f32> {
        if self.step == 1.0 {
            return pcm.to_vec();
        }
        self.left += pcm.len() as f64;
        self.input.extend_from_slice(pcm);
        self.run()
    }

    pub fn finish(&mut self) -> Vec<f32> {
        if self.step == 1.0 {
            return vec![];
        }
        self.input.resize(self.input.len() + SIDE + 1, 0.0);
        self.run()
    }

    fn run(&mut self) -> Vec<f32> {
        let mut out = vec![];
        // `left` counts the real input that is still ahead, so that the padding makes no sound.
        while self.left > 0.0 && self.pos as usize + SIDE < self.input.len() {
            let (at, part) = (self.pos as usize, self.pos.fract());
            let mut sum = 0.0;
            for i in 0..2 * SIDE {
                let x = i as f64 - (SIDE as f64 - 1.0) - part;
                sum += self.input[at + 1 + i - SIDE] as f64 * self.weight(x);
            }
            out.push(sum as f32);
            self.pos += self.step;
            self.left -= self.step;
        }
        let used = (self.pos as usize)
            .saturating_sub(SIDE)
            .min(self.input.len());
        self.input.drain(..used);
        self.pos -= used as f64;
        out
    }

    fn weight(&self, x: f64) -> f64 {
        if x.abs() >= SIDE as f64 {
            return 0.0;
        }
        let pi = std::f64::consts::PI;
        let window = 0.5 + 0.5 * (pi * x / SIDE as f64).cos();
        let y = pi * x * self.cutoff;
        window * self.cutoff * if y.abs() < 1e-9 { 1.0 } else { y.sin() / y }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn tone(hz: f32, rate: u32, len: usize) -> Vec<f32> {
        (0..len)
            .map(|i| 0.5 * (2.0 * PI * hz * i as f32 / rate as f32).sin())
            .collect()
    }

    /// The pitch, from the rising zero crossings of the middle part.
    fn pitch(pcm: &[f32], rate: u32) -> f32 {
        let mid = &pcm[pcm.len() / 4..pcm.len() * 3 / 4];
        let up: Vec<usize> = (1..mid.len())
            .filter(|&i| mid[i - 1] < 0.0 && mid[i] >= 0.0)
            .collect();
        (up.len() - 1) as f32 * rate as f32 / (up[up.len() - 1] - up[0]) as f32
    }

    fn in_pieces(pcm: &[f32], mut push: impl FnMut(&[f32]) -> Vec<f32>) -> Vec<f32> {
        pcm.chunks(1931).flat_map(&mut push).collect()
    }

    #[test]
    fn stretch_changes_length_and_keeps_pitch() {
        let pcm = tone(180.0, 24000, 48000);
        for speed in [0.5, 0.8, 1.0, 1.3, 2.0] {
            let mut s = Stretch::new(speed, 24000);
            let mut out = in_pieces(&pcm, |c| s.push(c));
            out.extend(s.finish());
            let want = pcm.len() as f64 / speed;
            assert!(
                (out.len() as f64 - want).abs() < 2.0,
                "{speed}: {} samples, want {want}",
                out.len()
            );
            let hz = pitch(&out, 24000);
            assert!((hz - 180.0).abs() < 4.0, "{speed}: pitch {hz}");
            let jump = out
                .windows(2)
                .map(|w| (w[1] - w[0]).abs())
                .fold(0.0, f32::max);
            assert!(jump < 0.06, "{speed}: a click of {jump}");
        }
    }

    #[test]
    fn stretch_survives_very_short_input() {
        for len in [0, 1, 100, 700] {
            let mut s = Stretch::new(1.7, 24000);
            let mut out = s.push(&tone(200.0, 24000, len));
            out.extend(s.finish());
            assert_eq!(out.len(), (len as f64 / 1.7) as usize);
        }
    }

    #[test]
    fn resample_is_the_same_tone_at_the_new_rate() {
        let pcm = tone(440.0, 24000, 24000);
        for to in [16000, 24000, 44100, 48000, 96000] {
            let mut r = Resample::new(24000, to);
            let mut out = in_pieces(&pcm, |c| r.push(c));
            out.extend(r.finish());
            assert!(
                (out.len() as i64 - to as i64).abs() <= 2,
                "{to}: {} samples",
                out.len()
            );
            let want = tone(440.0, to, out.len());
            for i in 200..out.len() - 200 {
                assert!(
                    (out[i] - want[i]).abs() < 0.01,
                    "{to} at {i}: {} want {}",
                    out[i],
                    want[i]
                );
            }
        }
    }
}
