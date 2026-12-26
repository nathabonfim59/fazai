//! Lines already spoken, in memory only: names on the screen can be private.

use std::collections::VecDeque;

/// Least recently used first.
pub struct Cache {
    lines: VecDeque<(String, Vec<i16>)>,
    size: usize,
    limit: usize,
}

impl Cache {
    pub fn new(limit: usize) -> Self {
        Self {
            lines: VecDeque::new(),
            size: 0,
            limit,
        }
    }

    pub fn get(&mut self, text: &str) -> Option<Vec<f32>> {
        let at = self.lines.iter().position(|(t, _)| t == text)?;
        let line = self.lines.remove(at)?;
        let pcm = line.1.iter().map(|&s| s as f32 / 32767.0).collect();
        self.lines.push_back(line);
        Some(pcm)
    }

    pub fn put(&mut self, text: &str, pcm: &[f32]) {
        let size = cost(text.len(), pcm.len());
        if size > self.limit || self.lines.iter().any(|(t, _)| t == text) {
            return;
        }
        while self.size + size > self.limit {
            let Some((t, p)) = self.lines.pop_front() else {
                break;
            };
            self.size -= cost(t.len(), p.len());
        }
        let pcm = pcm
            .iter()
            .map(|&s| (s.clamp(-1.0, 1.0) * 32767.0) as i16)
            .collect();
        self.lines.push_back((text.to_owned(), pcm));
        self.size += size;
    }
}

fn cost(text: usize, samples: usize) -> usize {
    text + 2 * samples
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn drops_the_least_recently_used() {
        let mut c = Cache::new(500);
        c.put("a", &[0.5; 100]);
        c.put("b", &[0.25; 100]);
        assert!((c.get("a").unwrap()[0] - 0.5).abs() < 0.001);
        c.put("c", &[0.0; 100]);
        assert!(c.get("b").is_none());
        assert!(c.get("a").is_some() && c.get("c").is_some());
        assert!(c.size <= 500);
    }

    #[test]
    fn never_grows_over_the_limit() {
        let mut c = Cache::new(500);
        c.put("long", &[0.0; 1000]);
        assert!(c.get("long").is_none());
        for i in 0..100 {
            c.put(&i.to_string(), &[0.0; 60]);
            c.put(&i.to_string(), &[0.0; 60]);
            assert!(c.size <= 500);
        }
        assert_eq!(
            c.size,
            c.lines
                .iter()
                .map(|(t, p)| cost(t.len(), p.len()))
                .sum::<usize>()
        );
    }
}
