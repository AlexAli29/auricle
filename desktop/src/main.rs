mod controls;
mod design;
mod product;
mod views;

use anyhow::{Result, bail};
use async_channel::Sender;
use auricle_desktop::{
    device::{selected, waybar},
    history::{self, Job, Workout, now_ms},
    ipc::{self, Event},
    motion::Motion,
    simulator,
};
use gpui::{prelude::*, *};
use serde_json::{Value, json};
use std::{
    borrow::Cow,
    collections::HashMap,
    env,
    fs::File,
    io::BufReader,
    path::PathBuf,
    thread,
    time::{Duration, Instant},
};

#[derive(rust_embed::RustEmbed)]
#[folder = "assets/"]
struct Assets;
impl AssetSource for Assets {
    fn load(&self, path: &str) -> Result<Option<Cow<'static, [u8]>>> {
        Ok(Self::get(path).map(|a| a.data))
    }
    fn list(&self, path: &str) -> Result<Vec<SharedString>> {
        Ok(Self::iter()
            .filter(|k| k.starts_with(path))
            .map(|k| k.into_owned().into())
            .collect())
    }
}

#[derive(Default)]
struct Options {
    sim: bool,
    replay: Option<PathBuf>,
    quick: bool,
    hud: bool,
    page: usize,
    device: String,
    theme: Option<String>,
    lang: Option<String>,
    demo: bool,
    bench: bool,
}
const PAGES: [&str; 7] = [
    "pods", "spatial", "heart", "profiles", "tune", "check", "sim",
];

fn main() -> Result<()> {
    let mut args = env::args().skip(1);
    let mut opts = Options::default();
    if env::args().any(|s| matches!(s.as_str(), "--sim" | "--demo" | "--replay"))
        && env::args().any(|s| matches!(s.as_str(), "--call" | "--waybar" | "--record"))
    {
        bail!("simulation cannot access the live socket")
    }
    while let Some(arg) = args.next() {
        let mut next = || {
            args.next()
                .ok_or_else(|| anyhow::anyhow!("missing value for {arg}"))
        };
        match arg.as_str() {
            "--sim" => opts.sim = true,
            "--demo" => {
                opts.sim = true;
                opts.demo = true
            }
            "--replay" => {
                opts.sim = true;
                opts.replay = Some(next()?.into())
            }
            "--hud" => opts.hud = true,
            "--quick" => opts.quick = true,
            "--device" => opts.device = next()?,
            "--theme" => opts.theme = Some(next()?),
            "--lang" => opts.lang = Some(next()?),
            "--bench" => opts.bench = true,
            "--page" => {
                let page = next()?;
                opts.page = PAGES
                    .iter()
                    .position(|p| p == &page)
                    .ok_or_else(|| anyhow::anyhow!("unknown page"))?
            }
            "--call" | "--waybar" => {
                let method = if arg == "--waybar" {
                    "get_state".to_string()
                } else {
                    next()?
                };
                let params = serde_json::from_str(&args.next().unwrap_or_else(|| "{}".into()))?;
                let result = ipc::call(&ipc::socket(), &method, params)?;
                println!(
                    "{}",
                    if arg == "--waybar" {
                        waybar(&result)
                    } else {
                        result
                    }
                );
                return Ok(());
            }
            "--record" => {
                let mut reader =
                    BufReader::new(std::os::unix::net::UnixStream::connect(ipc::socket())?);
                loop {
                    let v = ipc::frame(&mut reader)?;
                    if matches!(
                        v["event"].as_str(),
                        Some("state" | "head" | "settings" | "error")
                    ) {
                        println!("{}", json!({"time":now_ms(),"frame":v}))
                    }
                }
            }
            "-h" | "--help" => {
                println!(
                    "auricle-desktop [--quick | --hud] [--device ADDRESS] [--sim | --demo | --replay FILE]\n  [--theme system|dark|light] [--lang en|ru] [--page {}] [--bench]\n  --call METHOD [JSON] | --waybar | --record",
                    PAGES.join("|")
                );
                return Ok(());
            }
            _ => bail!("unknown argument {arg}"),
        }
    }
    if opts.page == 6 && !opts.sim {
        bail!("use --sim for simulator controls")
    }
    if opts.quick && opts.hud {
        bail!("select a single window mode")
    }
    let launched = Instant::now();
    let mut prefs = if opts.sim {
        json!({})
    } else {
        history::read(&history::directory().join("preferences.json"))?
    };
    if !prefs.is_object() {
        bail!("invalid desktop preferences")
    }
    if let Some(t) = &opts.theme {
        prefs["theme"] = json!(t)
    }
    if let Some(l) = &opts.lang {
        prefs["lang"] = json!(l)
    }
    let saved = json!({});
    let (jobs, requests) = async_channel::bounded(32);
    let (reports, results) = async_channel::bounded(32);
    let worker = thread::spawn(move || {
        while let Ok(job) = requests.recv_blocking() {
            let dir = history::directory();
            let refresh = matches!(job, Job::Load | Job::Session(_) | Job::Delete);
            let done = history::apply(&dir, job).and_then(|message| {
                let data = if refresh {
                    let mut summaries = history::read(&dir.join("workouts.json"))?;
                    history::summaries(&mut summaries);
                    Some(summaries)
                } else {
                    None
                };
                Ok((message, data))
            });
            if reports
                .send_blocking(done.map_err(|e| e.to_string()))
                .is_err()
            {
                break;
            }
        }
    });
    Application::new().with_assets(Assets).run(move |cx| {
        cx.on_window_closed(|cx| {
            if cx.windows().is_empty() {
                cx.quit()
            }
        })
        .detach();
        let (w, h) = if opts.hud {
            (410., 316.)
        } else if opts.quick {
            (430., 656.)
        } else {
            (620., 845.)
        };
        let display = if opts.hud {
            cx.displays().into_iter().find(|d| {
                d.uuid()
                    .ok()
                    .is_some_and(|id| prefs["display"] == id.to_string())
            })
        } else {
            None
        };
        let display_id = display.as_ref().map(|d| d.id());
        let mut bounds = Bounds::centered(display_id, size(px(w), px(h)), cx);
        if opts.hud
            && let Some(output) = display.or_else(|| cx.primary_display())
        {
            let rect = output.bounds();
            match prefs["position"].as_str() {
                Some("top") => bounds.origin.y = rect.top() + px(30.),
                Some("bottom") => bounds.origin.y = rect.bottom() - px(h + 30.),
                _ => (),
            }
        }
        let options = WindowOptions {
            window_bounds: Some(WindowBounds::Windowed(bounds)),
            display_id,
            titlebar: None,
            focus: !opts.hud,
            kind: if opts.hud {
                WindowKind::PopUp
            } else {
                WindowKind::Normal
            },
            window_min_size: Some(size(px(360.), px(280.))),
            app_id: Some(
                if opts.hud {
                    "dev.auricle.Hud"
                } else if opts.quick {
                    "dev.auricle.Quick"
                } else {
                    "dev.auricle.Desktop"
                }
                .into(),
            ),
            window_background: if prefs["solid"] == true {
                WindowBackgroundAppearance::Opaque
            } else {
                WindowBackgroundAppearance::Blurred
            },
            ..Default::default()
        };
        let hud = opts.hud;
        cx.open_window(options, move |win, cx| {
            cx.new(|cx| {
                win.set_window_title(if opts.sim {
                    "Auricle · Simulator"
                } else {
                    "Auricle"
                });
                let focus = cx.focus_handle();
                if !hud {
                    focus.focus(win)
                }
                cx.observe_window_appearance(win, |_: &mut Shell, _, cx| cx.notify())
                    .detach();
                let (state, settings) = if opts.sim {
                    simulator::initial()
                } else {
                    (Value::Null, Value::Null)
                };
                let mut app = Shell {
                    prefs,
                    settings,
                    state,
                    saved,
                    jobs,
                    focus,
                    launched,
                    opts,
                    motion: Motion::default(),
                    sender: None,
                    serial: 0,
                    pending: HashMap::new(),
                    notice: String::new(),
                    checks: Value::Null,
                    audio: Value::Null,
                    battery: Value::Null,
                    pose: Value::Null,
                    pose_time: None,
                    workout: Workout::default(),
                    confirm: false,
                    edit: None,
                    profile: 0,
                    hover: None,
                    pressed: false,
                    frames: vec![],
                    last_render: None,
                    closing: false,
                    angle: 155.,
                    tick: 0,
                    beat_phase: 0.,
                    beat_at: None,
                };
                cx.spawn(async move |this, cx| {
                    while let Ok(result) = results.recv().await {
                        let _ = this.update(cx, |app, cx| {
                            if let Some(message) = match result {
                                Err(e) => Some(e),
                                Ok((message, summary)) => {
                                    if let Some(h) = summary {
                                        app.saved = h;
                                        cx.notify()
                                    }
                                    (!message.is_empty()).then_some(message)
                                }
                            } {
                                app.notice = message;
                                cx.notify()
                            }
                        });
                    }
                })
                .detach();
                app.start(cx);
                app
            })
        })
        .expect("opening Auricle window");
        if !hud {
            cx.activate(true)
        }
    });
    let _ = worker.join();
    Ok(())
}

struct Shell {
    opts: Options,
    focus: FocusHandle,
    prefs: Value,
    settings: Value,
    state: Value,
    sender: Option<Sender<Value>>,
    serial: u64,
    pending: HashMap<u64, (&'static str, Value)>,
    notice: String,
    checks: Value,
    audio: Value,
    battery: Value,
    pose: Value,
    pose_time: Option<Instant>,
    motion: Motion,
    workout: Workout,
    confirm: bool,
    saved: Value,
    jobs: Sender<Job>,
    edit: Option<String>,
    profile: usize,
    hover: Option<usize>,
    pressed: bool,
    angle: f32,
    launched: Instant,
    frames: Vec<f32>,
    last_render: Option<Instant>,
    closing: bool,
    tick: usize,
    beat_phase: f32,
    beat_at: Option<Instant>,
}

impl Shell {
    fn ru(&self) -> bool {
        self.prefs["lang"]
            .as_str()
            .map(|v| v == "ru")
            .unwrap_or_else(|| {
                ["LC_ALL", "LC_MESSAGES", "LANG"]
                    .iter()
                    .find_map(|k| env::var(k).ok().filter(|v| !v.is_empty()))
                    .is_some_and(|l| l.starts_with("ru"))
            })
    }
    fn tr(&self, en: &'static str, ru: &'static str) -> &'static str {
        if self.ru() { ru } else { en }
    }
    fn device(&self) -> &Value {
        selected(&self.state, &self.opts.device).unwrap_or(&Value::Null)
    }
    fn save(&mut self, job: Job) {
        if !self.opts.sim && self.jobs.try_send(job).is_err() {
            self.notice = self
                .tr("Storage unavailable", "Хранилище недоступно")
                .into()
        }
    }
    fn end_workout(&mut self) {
        if let Some(session) = self.workout.finish(now_ms()) {
            if self.opts.sim {
                self.saved[session["start"].to_string()] = session.clone();
                history::summaries(&mut self.saved);
            } else {
                self.save(Job::Session(session));
            }
        }
    }
    fn start(&mut self, cx: &mut Context<Self>) {
        if self.opts.page == 2 {
            self.save(Job::Load)
        }
        if self.opts.hud {
            cx.spawn(async move |this, cx| {
                Timer::after(Duration::from_millis(3300)).await;
                let _ = this.update(cx, |s, cx| {
                    s.closing = true;
                    cx.notify()
                });
                Timer::after(Duration::from_millis(360)).await;
                let _ = cx.update(|cx| cx.quit());
            })
            .detach();
        }
        let events = if let Some(path) = &self.opts.replay {
            let (tx, rx) = async_channel::bounded(32);
            let path = path.clone();
            self.state = Value::Null;
            self.settings = Value::Null;
            thread::spawn(move || {
                let run = || -> Result<()> {
                    let mut r = BufReader::new(File::open(path)?);
                    let mut last = 0;
                    use std::io::BufRead;
                    while !r.fill_buf()?.is_empty() {
                        let line = ipc::frame(&mut r)?;
                        let now = line["time"].as_u64().unwrap_or(last + 300);
                        if last != 0 {
                            thread::sleep(Duration::from_millis(
                                now.saturating_sub(last).min(60000),
                            ))
                        }
                        last = now;
                        tx.send_blocking(Event::Frame(line.get("frame").cloned().unwrap_or(line)))?;
                    }
                    Ok(())
                };
                if let Err(e) = run() {
                    let _ = tx.send_blocking(Event::Offline(e.to_string()));
                }
            });
            Some(rx)
        } else if !self.opts.sim {
            Some(ipc::subscribe(ipc::socket()))
        } else {
            None
        };
        if let Some(rx) = events {
            cx.spawn(async move |this, cx| {
                while let Ok(msg) = rx.recv().await {
                    if this.update(cx, |app, cx| app.event(msg, cx)).is_err() {
                        break;
                    }
                }
            })
            .detach();
        } else {
            if self.opts.page == 5 {
                self.invoke("get_diagnostics", json!({}), cx)
            }
            if self.opts.page == 2 {
                self.invoke("set_heart_rate", json!({"enabled":true}), cx)
            }
            if self.opts.demo {
                cx.spawn(async move |this, cx| {
                    for step in 0.. {
                        if this
                            .update(cx, |s, cx| {
                                let d = &mut s.state["devices"][0];
                                let i = step % 8;
                                d["lid"] = json!(if i == 0 { "closed" } else { "open" });
                                d["ear"]["left"] = json!(match i {
                                    2 | 5 => "out_of_ear",
                                    3 | 4 => "in_ear",
                                    _ => "in_case",
                                });
                                d["ear"]["right"] = json!(match i {
                                    3 | 6 => "out_of_ear",
                                    4 | 5 => "in_ear",
                                    _ => "in_case",
                                });
                                cx.notify()
                            })
                            .is_err()
                        {
                            break;
                        }
                        Timer::after(Duration::from_millis(720)).await;
                    }
                })
                .detach();
            }
        }
        cx.on_release(|app, _| {
            app.end_workout();
            app.metrics()
        })
        .detach();
    }
    fn event(&mut self, event: Event, cx: &mut Context<Self>) {
        match event {
            Event::Ready(tx) => {
                self.sender = Some(tx);
                self.notice.clear();
                if self.opts.page == 5 {
                    self.invoke("get_diagnostics", json!({}), cx)
                }
            }
            Event::Offline(why) => {
                self.sender = None;
                self.pending.clear();
                self.state = Value::Null;
                self.settings = Value::Null;
                self.checks = Value::Null;
                self.audio = Value::Null;
                self.pose = Value::Null;
                self.end_workout();
                self.notice = if why.contains("os error 2") && !self.opts.sim {
                    String::new()
                } else {
                    why
                };
            }
            Event::Frame(v) => {
                let data = &v["data"];
                match v["event"].as_str() {
                    Some("state") => {
                        let before = self.device()["address"].clone();
                        let previous_profile = self.device()["audio_profile"].clone();
                        self.state = data.clone();
                        if self.opts.device.is_empty()
                            && let Some(addr) = self.device()["address"].as_str()
                        {
                            self.opts.device = addr.to_owned();
                        }
                        if before != self.device()["address"]
                            || self.device()["connected"] != true
                            || previous_profile != self.device()["audio_profile"]
                        {
                            self.audio = Value::Null;
                        }
                        if before != self.device()["address"] {
                            self.edit = None;
                            self.pose = Value::Null;
                        }
                        if self.workout.start != 0
                            && (self.device()["address"] != self.workout.address
                                || self.device()["heart_rate_enabled"] == false
                                || self.device()["aap_connected"] != true)
                        {
                            self.end_workout()
                        }
                    }
                    Some("settings") => self.settings = data.clone(),
                    Some("error") => {
                        self.notice = data["message"].as_str().unwrap_or("IPC error").into()
                    }
                    Some("heart_rate") => self.workout.record(data, now_ms()),
                    Some("head")
                        if self.opts.page == 1 && data["address"] == self.device()["address"] =>
                    {
                        self.pose = data.clone();
                        self.pose_time = Some(Instant::now());
                    }
                    Some(_) => return,
                    None => {
                        if let Some(e) = v["error"]["message"].as_str() {
                            self.notice = e.into()
                        }
                        if let Some(id) = v["id"].as_u64() {
                            let pending = self.pending.remove(&id);
                            if v.get("result").is_some() {
                                if id == 0 {
                                    self.settings = v["result"].clone()
                                } else if let Some((method, p)) = pending {
                                    self.response(method, &p, &v["result"], cx)
                                }
                            }
                        }
                    }
                }
            }
        }
        cx.notify()
    }
    fn response(&mut self, method: &str, p: &Value, result: &Value, cx: &mut Context<Self>) {
        match method {
            "get_audio_controls" | "set_audio_codec" | "set_balance"
                if p["address"] == self.device()["address"] =>
            {
                self.audio = result.clone()
            }
            "get_diagnostics" => {
                self.checks = result["checks"].clone();
                self.load_battery(cx);
            }
            "set_settings" if !self.opts.sim => self.settings = result.clone(),
            "set_heart_rate" if result["enabled"] == true => {
                self.workout = Workout {
                    start: now_ms(),
                    address: p["address"].as_str().unwrap_or_default().into(),
                    samples: vec![],
                };
                let start = self.workout.start;
                cx.spawn(async move|this,cx|loop{
                    Timer::after(Duration::from_secs(1)).await;
                    if !this.update(cx,|s,cx|{
                        if s.workout.start!=start{return false}
                        if s.opts.sim && s.opts.replay.is_none(){
                            let bpm=[82,86,93,96,92,98,105,101,104,97,95,94,88,84][s.tick%14];
                            s.tick+=1;
                            let t=now_ms();
                            s.workout.record(&json!({"address":s.workout.address,"timestamp_ms":t,"bpm":bpm,"quality":"good"}),t);
                        }
                        cx.notify();true
                    }).unwrap_or(false){break}
                }).detach();
            }
            "set_heart_rate" => self.end_workout(),
            "rename_device" | "set_device_setting" | "set_device_level" if !self.opts.sim => {
                self.notice = self
                    .tr(
                        "Sent to AirPods. Waiting for readback.",
                        "Отправлено. Ожидаем данные от AirPods.",
                    )
                    .into()
            }
            _ => (),
        }
    }
    fn invoke(&mut self, method: &'static str, mut params: Value, cx: &mut Context<Self>) {
        self.notice.clear();
        if !matches!(method, "get_diagnostics" | "set_settings" | "spatial_test") {
            params["address"] = self.device()["address"].clone()
        }
        if self.opts.sim {
            if self.opts.replay.is_some() || self.device().is_null() {
                self.notice = self
                    .tr("Replay · read only", "Повтор · только чтение")
                    .into();
                cx.notify();
                return;
            }
            let result = simulator::change(&mut self.state, &mut self.settings, method, &params);
            if self.workout.start != 0 && self.device()["aap_connected"] != true {
                self.end_workout()
            }
            if result.is_null() {
                self.notice = self.tr("Device required", "Нужно устройство").into()
            } else {
                self.response(method, &params, &result, cx)
            }
        } else if let Some(tx) = &self.sender {
            self.serial += 1;
            let id = self.serial;
            if self.pending.len() >= 32
                || tx
                    .try_send(ipc::request(id, method, params.clone()))
                    .is_err()
            {
                self.notice = self.tr("Service busy", "Сервис занят").into();
            } else {
                self.pending.insert(id, (method, params));
                cx.spawn(async move |this, cx| {
                    Timer::after(Duration::from_secs(30)).await;
                    let _ = this.update(cx, |s, cx| {
                        if let Some((method, _)) = s.pending.remove(&id) {
                            // Closing the owner socket also stops a late sensor start.
                            if method == "set_heart_rate"
                                && let Some(tx) = s.sender.take()
                            {
                                tx.close();
                            }
                            s.notice = "IPC timeout".into();
                            cx.notify()
                        }
                    });
                })
                .detach();
            }
        } else {
            self.notice = self.tr("Service offline", "Нет связи со службой").into()
        }
        cx.notify()
    }
    fn metrics(&mut self) {
        if self.opts.bench && !self.frames.is_empty() {
            self.frames.sort_by(f32::total_cmp);
            let percentile =
                |q: f32| self.frames[((self.frames.len() - 1) as f32 * q).round() as usize];
            eprintln!(
                "interval_ms n={} p50={:.2} p95={:.2} p99={:.2}",
                self.frames.len(),
                percentile(0.5),
                percentile(0.95),
                percentile(0.99)
            );
        }
    }
}
