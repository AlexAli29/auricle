use serde_json::{Value, json};
use std::{
    env,
    fs::{self, OpenOptions},
    io::{self, Write},
    os::unix::fs::{DirBuilderExt, OpenOptionsExt},
    path::{Path, PathBuf},
    time::{SystemTime, UNIX_EPOCH},
};

pub fn now_ms() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_millis() as u64
}
pub fn directory() -> PathBuf {
    env::var_os("XDG_DATA_HOME")
        .filter(|x| Path::new(x).is_absolute())
        .map(PathBuf::from)
        .unwrap_or_else(|| PathBuf::from(env::var_os("HOME").expect("HOME")).join(".local/share"))
        .join("auricle/desktop")
}

pub fn read(path: &Path) -> io::Result<Value> {
    match fs::read(path) {
        Ok(bytes) => serde_json::from_slice(&bytes).map_err(io::Error::other),
        Err(e) if e.kind() == io::ErrorKind::NotFound => Ok(json!({})),
        Err(e) => Err(e),
    }
}

fn save(path: &Path, bytes: &[u8]) -> io::Result<()> {
    fs::DirBuilder::new()
        .mode(0o700)
        .recursive(true)
        .create(path.parent().unwrap())?;
    let tmp = path.with_extension(format!("{}.tmp", std::process::id()));
    let mut f = OpenOptions::new()
        .write(true)
        .create_new(true)
        .mode(0o600)
        .open(&tmp)?;
    let result = f
        .write_all(bytes)
        .and_then(|_| f.sync_all())
        .and_then(|_| fs::rename(&tmp, path));
    if result.is_err() {
        let _ = fs::remove_file(tmp);
    }
    result
}

pub fn summaries(history: &mut Value) {
    if let Some(sessions) = history.as_object_mut() {
        for session in sessions.values_mut() {
            if let Some(samples) = session["samples"].as_array() {
                let mean = stats(samples).map(|v| v.0);
                session["average"] = json!(mean);
                session.as_object_mut().unwrap().remove("samples");
            }
        }
    }
}
pub enum Job {
    Load,
    Preferences(Value),
    Session(Value),
    Delete,
    Export,
}
pub fn apply(dir: &Path, job: Job) -> io::Result<String> {
    fs::DirBuilder::new()
        .mode(0o700)
        .recursive(true)
        .create(dir)?;
    // Keep read-modify-write and erasure serialized across GPUI processes.
    let lock = OpenOptions::new()
        .mode(0o600)
        .create(true)
        .truncate(false)
        .write(true)
        .open(dir.join(".lock"))?;
    lock.lock()?;
    let path = dir.join("workouts.json");
    let export = dir.join("workouts.csv");
    match job {
        Job::Load => return Ok(String::new()),
        Job::Preferences(value) => {
            save(&dir.join("preferences.json"), value.to_string().as_bytes())?
        }
        Job::Session(value) => {
            let mut history = read(&path)?;
            let key = value["start"].to_string();
            history[key] = value;
            save(&path, history.to_string().as_bytes())?;
        }
        Job::Delete => {
            for p in [export, path] {
                if let Err(e) = fs::remove_file(p)
                    && e.kind() != io::ErrorKind::NotFound
                {
                    return Err(e);
                }
            }
        }
        Job::Export => {
            let h = read(&path)?;
            let mut csv = String::from("session_start_ms,timestamp_ms,bpm,quality\n");
            if let Some(map) = h.as_object() {
                for v in map.values() {
                    if let Some(rows) = v["samples"].as_array() {
                        for row in rows {
                            let quality = match row[2].as_str() {
                                Some("poor") => "poor",
                                Some("good") => "good",
                                _ => "unknown",
                            };
                            csv += &format!(
                                "{},{},{},{}\n",
                                v["start"].as_u64().unwrap_or(0),
                                row[0].as_u64().unwrap_or(0),
                                row[1].as_u64().unwrap_or(0),
                                quality
                            );
                        }
                    }
                }
            }
            save(&export, csv.as_bytes())?;
            return Ok(export.display().to_string());
        }
    }
    Ok(String::new())
}

#[derive(Default)]
pub struct Workout {
    pub start: u64,
    pub address: String,
    pub samples: Vec<Value>,
}
impl Workout {
    pub fn record(&mut self, data: &Value, now: u64) {
        let Some(bpm) = data["bpm"].as_u64().filter(|v| (1..=300).contains(v)) else {
            return;
        };
        let Some(t) = data["timestamp_ms"].as_u64() else {
            return;
        };
        if self.start == 0
            || data["address"] != self.address
            || t < self.start
            || t.abs_diff(now) > 5000
            || self
                .samples
                .last()
                .is_some_and(|s| s[0].as_u64().unwrap() >= t)
        {
            return;
        }
        self.samples.push(json!([t, bpm, data["quality"]]));
    }
    pub fn live(&self, now: u64) -> Option<u64> {
        let sample = self.samples.last()?;
        (sample[0].as_u64()?.abs_diff(now) <= 5000 && sample[2] != "poor")
            .then(|| sample[1].as_u64())
            .flatten()
    }
    pub fn finish(&mut self, now: u64) -> Option<Value> {
        let old = std::mem::take(self);
        if old.samples.is_empty() {
            return None;
        }
        Some(
            json!({"start":old.start,"seconds":now.saturating_sub(old.start)/1000,"samples":old.samples}),
        )
    }
}
pub fn stats(samples: &[Value]) -> Option<(u64, u64, u64)> {
    let mut values = samples
        .iter()
        .filter(|s| s[2] != "poor")
        .filter_map(|s| s[1].as_u64());
    let first = values.next()?;
    let (sum, n, min, max) = values.fold((first, 1, first, first), |(sum, n, min, max), b| {
        (sum + b, n + 1, min.min(b), max.max(b))
    });
    Some(((sum + n / 2) / n, min, max))
}
pub fn date(ms: u64) -> String {
    let seconds = (ms / 1000) as libc::time_t;
    let mut tm = std::mem::MaybeUninit::<libc::tm>::uninit();
    // SAFETY: localtime_r writes our private tm buffer and signals failure with null.
    let time = unsafe {
        if libc::localtime_r(&seconds, tm.as_mut_ptr()).is_null() {
            return "—".into();
        }
        tm.assume_init()
    };
    format!(
        "{:04}-{:02}-{:02} {:02}:{:02}",
        time.tm_year + 1900,
        time.tm_mon + 1,
        time.tm_mday,
        time.tm_hour,
        time.tm_min
    )
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn stale_and_other_address_excluded() {
        let mut w = Workout {
            start: 1000,
            address: "A".into(),
            ..Default::default()
        };
        for (key, t) in [("B", 1100), ("A", 1200), ("A", 1200), ("A", 1100)] {
            w.record(&json!({"address":key,"timestamp_ms":t,"bpm":81}), 1300);
        }
        assert_eq!(w.samples.len(), 1);
        assert_eq!(w.live(2000), Some(81));
        assert_eq!(w.live(6201), None);
    }
    #[test]
    fn parallel_saves_do_not_drop_sessions() {
        let dir = env::temp_dir().join(format!(
            "auricle-parallel-{}-{}",
            std::process::id(),
            now_ms()
        ));
        std::thread::scope(|scope| {
            for id in 0..8 {
                let path = &dir;
                scope.spawn(move || {
                    apply(path, Job::Session(json!({"start":id,"samples":[]}))).unwrap()
                });
            }
        });
        assert_eq!(
            read(&dir.join("workouts.json"))
                .unwrap()
                .as_object()
                .unwrap()
                .len(),
            8
        );
        apply(&dir, Job::Delete).unwrap();
        fs::remove_file(dir.join(".lock")).unwrap();
        fs::remove_dir(dir).unwrap();
    }
    #[test]
    fn roundtrip_and_erasure() {
        let dir = env::temp_dir().join(format!("auricle-{}-{}", std::process::id(), now_ms()));
        apply(
            &dir,
            Job::Session(json!({"start":12,"samples":[[13,75,"good"]]})),
        )
        .unwrap();
        let csv = apply(&dir, Job::Export).unwrap();
        assert!(fs::read_to_string(csv).unwrap().contains("12,13,75,good"));
        apply(&dir, Job::Delete).unwrap();
        fs::remove_file(dir.join(".lock")).unwrap();
        fs::remove_dir(dir).unwrap();
    }
}
