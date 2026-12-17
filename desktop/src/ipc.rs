//! Private, newline-delimited JSON transport shared by GPUI and the CLI.
use anyhow::{Result, bail, ensure};
use async_channel::{Receiver, Sender, bounded};
use serde_json::{Value, json};
use std::{
    env,
    io::{BufRead, BufReader, Read, Write},
    net::Shutdown,
    os::unix::net::UnixStream,
    path::{Path, PathBuf},
    thread,
    time::Duration,
};

pub fn socket() -> PathBuf {
    let runtime = env::var_os("XDG_RUNTIME_DIR")
        .filter(|dir| !dir.is_empty())
        .map(PathBuf::from)
        .unwrap_or_else(|| {
            // SAFETY: getuid takes no arguments and has no failure mode on Linux.
            PathBuf::from(format!("/run/user/{}", unsafe { libc::getuid() }))
        });
    runtime.join("auricle/ipc.sock")
}

pub fn frame(reader: &mut impl BufRead) -> Result<Value> {
    let mut line = Vec::new();
    let n = reader.take(1 << 20).read_until(b'\n', &mut line)?;
    ensure!(n > 0, "auricled closed the connection");
    ensure!(
        line.last() == Some(&b'\n'),
        "oversized or truncated IPC frame"
    );
    let value: Value = serde_json::from_slice(&line)?;
    ensure!(value.is_object(), "expected an IPC object");
    Ok(value)
}

pub fn request(id: u64, method: &str, params: Value) -> Value {
    json!({"id": id, "method":method, "params":params})
}

pub fn call(path: &Path, method: &str, params: Value) -> Result<Value> {
    let mut stream = UnixStream::connect(path)?;
    stream.set_write_timeout(Some(Duration::from_secs(3)))?;
    writeln!(stream, "{}", request(1, method, params))?;
    let mut reader = BufReader::new(stream);
    let deadline = std::time::Instant::now() + Duration::from_secs(30);
    loop {
        let remaining = deadline.saturating_duration_since(std::time::Instant::now());
        ensure!(!remaining.is_zero(), "IPC timeout");
        reader.get_ref().set_read_timeout(Some(remaining))?;
        let v = frame(&mut reader)?;
        if v["id"] == 1 {
            if let Some(e) = v.get("error") {
                bail!("{e}")
            }
            return Ok(v["result"].clone());
        }
    }
}

pub enum Event {
    Ready(Sender<Value>),
    Frame(Value),
    Offline(String),
}

// A new bounded command queue per connection prevents replay after a reconnect.
// Both directions use the same stream so session-owned sensors stop on close.
fn session(stream: UnixStream, events: &Sender<Event>) -> Result<()> {
    stream.set_write_timeout(Some(Duration::from_secs(3)))?;
    let mut writer = stream.try_clone()?;
    let (send, recv) = bounded::<Value>(32);
    send.try_send(request(0, "get_settings", json!({})))?;
    events.send_blocking(Event::Ready(send))?;
    let cancel = recv.clone();
    let handle = thread::spawn(move || {
        while let Ok(value) = recv.recv_blocking() {
            if writeln!(writer, "{value}").is_err() {
                break;
            }
        }
        let _ = writer.shutdown(Shutdown::Both);
    });
    let mut reader = BufReader::new(stream);
    let result = (|| loop {
        let value = frame(&mut reader)?;
        events.send_blocking(Event::Frame(value))?;
    })();
    let _ = reader.get_ref().shutdown(Shutdown::Both);
    cancel.close();
    handle
        .join()
        .map_err(|_| anyhow::anyhow!("IPC writer panicked"))?;
    result
}

pub fn subscribe(path: PathBuf) -> Receiver<Event> {
    let (tx, rx) = bounded(64);
    thread::spawn(move || {
        let mut backoff = 250;
        let mut last = String::new();
        while !tx.is_closed() {
            let err = match UnixStream::connect(&path) {
                Ok(stream) => {
                    last.clear();
                    backoff = 250;
                    match session(stream, &tx) {
                        Ok(()) => break,
                        Err(e) => e.to_string(),
                    }
                }
                Err(e) => e.to_string(),
            };
            if err != last {
                if tx.send_blocking(Event::Offline(err.clone())).is_err() {
                    break;
                }
                last = err;
            }
            thread::sleep(Duration::from_millis(backoff));
            backoff = (backoff * 2).min(5000);
        }
    });
    rx
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::os::unix::net::UnixListener;

    #[test]
    fn framing() {
        let mut bytes = &b"{\"id\":1}\n{\"event\":\"state\"}\n"[..];
        assert_eq!(frame(&mut bytes).unwrap()["id"], 1);
        assert_eq!(frame(&mut bytes).unwrap()["event"], "state");
        for bytes in [b"{}".as_slice(), b"[]\n", b"x\n", &vec![b' '; 1 << 20]] {
            assert!(frame(&mut &bytes[..]).is_err());
        }
    }

    #[test]
    fn reconnect_does_not_forward_old_commands() {
        let path = env::temp_dir().join(format!("auricle-test-{}.sock", std::process::id()));
        let listener = UnixListener::bind(&path).unwrap();
        let events = subscribe(path.clone());
        let (mut one, _) = listener.accept().unwrap();
        let Event::Ready(old) = events.recv_blocking().unwrap() else {
            panic!()
        };
        writeln!(one, "{}", json!({"event":"state","data":{"devices":null}})).unwrap();
        assert!(matches!(events.recv_blocking().unwrap(), Event::Frame(_)));
        drop(one);
        assert!(matches!(events.recv_blocking().unwrap(), Event::Offline(_)));
        let (two, _) = listener.accept().unwrap();
        let Event::Ready(new) = events.recv_blocking().unwrap() else {
            panic!()
        };
        let _ = old.try_send(request(5, "rename_device", json!({})));
        new.try_send(request(6, "ping", json!({}))).unwrap();
        two.set_read_timeout(Some(Duration::from_secs(2))).unwrap();
        let mut r = BufReader::new(two);
        assert_eq!(frame(&mut r).unwrap()["method"], "get_settings");
        assert_eq!(frame(&mut r).unwrap()["id"], 6);
        std::fs::remove_file(path).unwrap();
    }
}
