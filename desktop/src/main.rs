mod controls;
mod design;
mod glass;
mod product;
mod readback;
mod segments;
mod views;

use anyhow::{Result, bail};
use async_channel::Sender;
#[cfg(feature = "simulator")]
use auricle_desktop::simulator;
use auricle_desktop::{
    device::{selected, waybar},
    history::{self, Job, Workout, now_ms},
    ipc::{self, Event},
    motion::Motion,
};
use gpui::{prelude::*, *};
use serde_json::{Value, json};
use std::{
    borrow::Cow,
    collections::HashMap,
    env,
    io::BufReader,
    thread,
    time::{Duration, Instant},
};

#[derive(rust_embed::RustEmbed)]
#[folder = "assets/"]
struct Assets;
impl AssetSource for Assets {
    fn load(&self, path: &str) -> Result<Option<Cow<'static, [u8]>>> {
        #[cfg(feature = "simulator")]
        if path == "icons/sim.svg" {
            return Ok(Some(Cow::Borrowed(include_bytes!("../dev/sim.svg"))));
        }
        if path == "brand.png" {
            return Ok(Some(Cow::Borrowed(include_bytes!(
                "../../data/icons/hicolor/64x64/apps/dev.auricle.Auricle.png"
            ))));
        }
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
    #[cfg(feature = "simulator")]
    sim: bool,
    #[cfg(feature = "simulator")]
    model: Option<String>,
    #[cfg(feature = "simulator")]
    replay: Option<std::path::PathBuf>,
    quick: bool,
    hud: bool,
    page: usize,
    device: String,
    theme: Option<String>,
    lang: Option<String>,
    #[cfg(feature = "simulator")]
    demo: bool,
    #[cfg(feature = "simulator")]
    studio: bool,
    #[cfg(feature = "simulator")]
    finish: Option<String>,
    bench: bool,
}
const PAGES: &[&str] = &[
    "pods",
    "spatial",
    "heart",
    "profiles",
    "tune",
    "check",
    #[cfg(feature = "simulator")]
    "sim",
];

impl Options {
    fn simulated(&self) -> bool {
        #[cfg(feature = "simulator")]
        {
            self.sim
        }
        #[cfg(not(feature = "simulator"))]
        {
            false
        }
    }

    fn replaying(&self) -> bool {
        #[cfg(feature = "simulator")]
        {
            self.replay.is_some()
        }
        #[cfg(not(feature = "simulator"))]
        {
            false
        }
    }

    fn studio(&self) -> bool {
        #[cfg(feature = "simulator")]
        {
            self.studio
        }
        #[cfg(not(feature = "simulator"))]
        {
            false
        }
    }
    fn page_count(&self) -> usize {
        #[cfg(feature = "simulator")]
        if self.sim && !self.demo && !self.replaying() {
            return PAGES.len();
        }
        6
    }
}

fn main() -> Result<()> {
    let mut args = env::args().skip(1);
    let mut opts = Options::default();
    #[cfg(feature = "simulator")]
    if env::args().any(|s| {
        matches!(
            s.as_str(),
            "--studio" | "--finish" | "--sim" | "--demo" | "--replay" | "--model"
        )
    }) && env::args().any(|s| matches!(s.as_str(), "--call" | "--waybar" | "--record"))
    {
        bail!("simulation cannot access the live socket")
    }
    while let Some(arg) = args.next() {
        let mut next = || {
            args.next()
                .ok_or_else(|| anyhow::anyhow!("missing value for {arg}"))
        };
        match arg.as_str() {
            #[cfg(feature = "simulator")]
            "--sim" => opts.sim = true,
            #[cfg(feature = "simulator")]
            "--studio" => {
                opts.sim = true;
                opts.studio = true;
            }
            #[cfg(feature = "simulator")]
            "--finish" => opts.finish = Some(next()?),
            #[cfg(feature = "simulator")]
            "--model" => {
                let id = next()?;
                if auricle_desktop::device::model(&id).is_none() {
                    bail!("unknown AirPods model: {id}")
                }
                opts.model = Some(id);
            }
            #[cfg(feature = "simulator")]
            "--demo" => {
                opts.sim = true;
                opts.demo = true
            }
            #[cfg(feature = "simulator")]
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
                if args.next().is_some() {
                    bail!("unexpected arguments after {arg}")
                }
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
                if args.next().is_some() {
                    bail!("unexpected arguments after --record")
                }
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
                    "auricle-desktop [--quick | --hud] [--device ADDRESS]\n  [--theme system|dark|light] [--lang en|ru] [--page {}] [--bench]\n  --call METHOD [JSON] | --waybar | --record",
                    PAGES.join("|")
                );
                #[cfg(feature = "simulator")]
                println!(
                    "  (--sim | --demo | --studio) [--model ID] [--finish NAME] | --replay FILE\n  Simulator models: {}",
                    auricle_desktop::device::catalog()
                        .iter()
                        .filter_map(|m| m["id"].as_str())
                        .collect::<Vec<_>>()
                        .join(", ")
                );
                return Ok(());
            }
            _ => bail!("unknown argument {arg}"),
        }
    }
    #[cfg(feature = "simulator")]
    if opts.model.is_some() && (!opts.sim || opts.replay.is_some()) {
        bail!("--model requires --sim or --demo and cannot be used with replay")
    }
    #[cfg(feature = "simulator")]
    if opts.studio && (opts.demo || opts.replaying())
        || opts.finish.is_some() && (!opts.sim || opts.replaying())
    {
        bail!("select one simulator source")
    }
    #[cfg(feature = "simulator")]
    if let Some(finish) = &opts.finish {
        let id = opts.model.as_deref().unwrap_or("pro-3");
        let model = auricle_desktop::studio::Model::for_device(&json!({"model_id":id}));
        if !model.options().contains(&finish.as_str()) {
            bail!("unknown finish for {id}: {finish}")
        }
    }
    #[cfg(feature = "simulator")]
    if opts.demo && opts.replaying() {
        bail!("--demo cannot replay a recording")
    }
    #[cfg(feature = "simulator")]
    if opts.page >= opts.page_count() {
        bail!("use --sim for simulator controls")
    }
    if opts.quick && opts.hud {
        bail!("select a single window mode")
    }
    let launched = Instant::now();
    let mut prefs = if opts.simulated() {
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
                let title = "Auricle";
                #[cfg(feature = "simulator")]
                let title = if opts.demo {
                    "Auricle · Demo"
                } else if opts.sim {
                    "Auricle · Simulator"
                } else {
                    title
                };
                win.set_window_title(title);
                let focus = cx.focus_handle();
                if !hud {
                    focus.focus(win)
                }
                cx.observe_window_appearance(win, |_: &mut Shell, _, cx| cx.notify())
                    .detach();
                let (state, settings) = (Value::Null, Value::Null);
                #[cfg(feature = "simulator")]
                let (state, settings) = if opts.sim && !opts.replaying() {
                    let (mut state, settings) = simulator::initial();
                    if let Some(id) = &opts.model {
                        simulator::select_model(&mut state, id);
                    }
                    if let Some(value) = &opts.finish {
                        state["devices"][0]["finish"] = json!(value);
                    }
                    if opts.studio {
                        simulator::waiting(&mut state);
                    }
                    (state, settings)
                } else {
                    (state, settings)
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
                    product: product::Player::new(),
                    sender: None,
                    serial: 0,
                    pending: HashMap::new(),
                    change: None,
                    notice: String::new(),
                    link_error: String::new(),
                    hud_identity: Value::Null,
                    checks: Value::Null,
                    audio: Value::Null,
                    battery: Value::Null,
                    pose: Value::Null,
                    pose_time: None,
                    workout: Workout::default(),
                    confirm: false,
                    edit: None,
                    profile: 0,
                    frames: vec![],
                    last_render: None,
                    closing: false,
                    light: 0.35,
                    drag: None,
                    #[cfg(feature = "simulator")]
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
    change: Option<readback::Change>,
    notice: String,
    link_error: String,
    hud_identity: Value,
    checks: Value,
    audio: Value,
    battery: Value,
    pose: Value,
    pose_time: Option<Instant>,
    motion: Motion,
    product: product::Player,
    workout: Workout,
    confirm: bool,
    saved: Value,
    jobs: Sender<Job>,
    edit: Option<String>,
    profile: usize,
    light: f32,
    drag: Option<segments::Drag>,
    launched: Instant,
    frames: Vec<f32>,
    last_render: Option<Instant>,
    closing: bool,
    #[cfg(feature = "simulator")]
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
        if !self.opts.simulated() && self.jobs.try_send(job).is_err() {
            self.notice = self
                .tr("Storage unavailable", "Хранилище недоступно")
                .into()
        }
    }
    fn end_workout(&mut self) {
        if let Some(session) = self.workout.finish(now_ms()) {
            if self.opts.simulated() {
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
                // Keep an opt-in HUD around for the result of an observed link.
                // No pairing timeout or success is inferred from its lifetime.
                for _ in 0..45 {
                    Timer::after(Duration::from_millis(1000)).await;
                    let wait = this.update(cx, |s, _| product::waiting(&s.overview_device()));
                    if !matches!(wait, Ok(true)) {
                        break;
                    }
                }
                Timer::after(Duration::from_millis(2300)).await;
                let _ = this.update(cx, |s, cx| {
                    s.closing = true;
                    cx.notify()
                });
                Timer::after(Duration::from_millis(360)).await;
                let _ = cx.update(|cx| cx.quit());
            })
            .detach();
        }
        let events = (!self.opts.simulated()).then(|| ipc::subscribe(ipc::socket()));
        #[cfg(feature = "simulator")]
        let events = events.or_else(|| self.opts.replay.clone().map(simulator::replay));
        if let Some(rx) = events {
            cx.spawn(async move |this, cx| {
                while let Ok(msg) = rx.recv().await {
                    if this.update(cx, |app, cx| app.event(msg, cx)).is_err() {
                        break;
                    }
                }
            })
            .detach();
        }
        #[cfg(feature = "simulator")]
        if self.opts.sim && !self.opts.replaying() {
            if self.opts.page == 5 {
                self.invoke("get_diagnostics", json!({}), cx)
            }
            if self.opts.page == 2 && self.device()["capabilities"]["heart_rate"] == true {
                self.invoke("set_heart_rate", json!({"enabled":true}), cx)
            }
            if self.opts.demo {
                cx.spawn(async move |this, cx| {
                    for step in 0.. {
                        if this
                            .update(cx, |s, cx| {
                                let d = &mut s.state["devices"][0];
                                if auricle_desktop::device::headset(d) {
                                    return;
                                }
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
                self.link_error.clear();
                if self.opts.page == 5 {
                    self.invoke("get_diagnostics", json!({}), cx)
                }
            }
            Event::Offline(why) => {
                self.sender = None;
                self.link_error.clear();
                self.pending.clear();
                self.change = None;
                self.state = Value::Null;
                self.settings = Value::Null;
                self.checks = Value::Null;
                self.audio = Value::Null;
                self.pose = Value::Null;
                self.end_workout();
                self.notice = if why.contains("os error 2") && !self.opts.simulated() {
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
                        let was_waiting = product::waiting(self.device());
                        let was_connected = self.device()["connected"] == true;
                        let previous_profile = self.device()["audio_profile"].clone();
                        self.state = data.clone();
                        if self.opts.device.is_empty()
                            && let Some(addr) = self.device()["address"].as_str()
                        {
                            self.opts.device = addr.to_owned();
                        }
                        // A failure belongs to one attempt. Battery updates must
                        // not dismiss it or keep it across the next connection.
                        if before != self.device()["address"]
                            || !was_waiting && product::waiting(self.device())
                            || was_connected != (self.device()["connected"] == true)
                        {
                            self.link_error.clear();
                        }
                        if before != self.device()["address"]
                            || self.device()["connected"] != true
                            || previous_profile != self.device()["audio_profile"]
                        {
                            self.audio = Value::Null;
                        }
                        if before != self.device()["address"] {
                            self.edit = None;
                        }
                        if before != self.device()["address"]
                            || self.device()["aap_connected"] != true
                            || self.state["spatial"]["mode"] != "tracked"
                        {
                            self.pose = Value::Null;
                            self.pose_time = None;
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
                        let current = self.device()["address"]
                            .as_str()
                            .unwrap_or(&self.opts.device);
                        if data["address"]
                            .as_str()
                            .is_none_or(|a| a.eq_ignore_ascii_case(current))
                        {
                            self.link_error = data["message"].as_str().unwrap_or("IPC error").into()
                        }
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
                        if let Some(id) = v["id"].as_u64() {
                            let pending = self.pending.remove(&id);
                            if id != 0 && pending.is_none() {
                                // A timed-out response cannot complete a newer request.
                                return;
                            }
                            if let Some(e) = v["error"]["message"].as_str() {
                                if self.change.as_ref().is_some_and(|c| c.id == id) {
                                    self.change = None;
                                    self.notice = self.tr(
                                        "Could not send the change. Check the AirPods connection.",
                                        "Не удалось отправить команду. Проверьте подключение AirPods.",
                                    ).into();
                                } else {
                                    self.notice = match e {
                                        "no fresh head sample" | "no valid gravity reference" => self.tr(
                                            "Waiting for motion. Face the screen and try again.",
                                            "Ждём данные о движении. Посмотрите на экран и попробуйте снова.",
                                        ),
                                        _ => e,
                                    }.into();
                                }
                            } else if v.get("result").is_some() {
                                if let Some(c) = &mut self.change
                                    && c.id == id
                                {
                                    c.accepted = true;
                                }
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
        self.check_change();
        cx.notify()
    }
    fn check_change(&mut self) {
        if let Some(c) = &self.change {
            match c.outcome(self.device()) {
                readback::Outcome::Waiting => (),
                readback::Outcome::Applied => self.change = None,
                readback::Outcome::Interrupted => {
                    self.pending.remove(&c.id);
                    self.change = None;
                    self.notice = self
                        .tr(
                            "Connection changed before AirPods confirmed.",
                            "Подключение изменилось до подтверждения команды.",
                        )
                        .into();
                }
            }
        }
    }
    fn unconfirmed(&self, change: &readback::Change) -> String {
        if let Some(mode) = change.params["mode"].as_str() {
            let name = self.mode_label(mode);
            let current = self.mode_label(self.device()["noise_mode"].as_str().unwrap_or_default());
            if self.ru() {
                format!("AirPods не подтвердили режим «{name}». Сейчас — «{current}».")
            } else {
                format!("AirPods didn't confirm {name}. Current mode: {current}.")
            }
        } else {
            self.tr(
                "AirPods didn't confirm the change. Showing the last reported value.",
                "AirPods не подтвердили изменение. Показано последнее известное значение.",
            )
            .into()
        }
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
            "set_settings" if !self.opts.simulated() => self.settings = result.clone(),
            "set_heart_rate" if result["enabled"] == true => {
                self.workout = Workout {
                    start: now_ms(),
                    address: p["address"].as_str().unwrap_or_default().into(),
                    samples: vec![],
                };
                let start = self.workout.start;
                cx.spawn(async move |this, cx| {
                    loop {
                        Timer::after(Duration::from_secs(1)).await;
                        let running = this.update(cx, |s, cx| {
                            if s.workout.start != start {
                                return false;
                            }
                            #[cfg(feature = "simulator")]
                            if s.opts.sim && !s.opts.replaying() {
                                let t = now_ms();
                                let sample = simulator::pulse(&s.workout.address, t, s.tick);
                                s.tick += 1;
                                s.workout.record(&sample, t);
                            }
                            cx.notify();
                            true
                        });
                        if !matches!(running, Ok(true)) {
                            break;
                        }
                    }
                })
                .detach();
            }
            "set_heart_rate" => self.end_workout(),
            "rename_device" if !self.opts.simulated() => {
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
        if matches!(method, "connect_device" | "disconnect_device") {
            self.link_error.clear();
        }
        if !matches!(method, "get_diagnostics" | "set_settings" | "spatial_test") {
            params["address"] = self.device()["address"].clone()
        }
        #[cfg(feature = "simulator")]
        if self.opts.sim {
            if self.opts.replaying() || self.device().is_null() {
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
            cx.notify();
            return;
        }
        if let Some(tx) = &self.sender {
            self.serial += 1;
            let id = self.serial;
            let change = readback::Change::new(id, method, &params);
            if let Some(request) = &change
                && (self.change.is_some() || request.matches(self.device()))
            {
                cx.notify();
                return;
            }
            if self.pending.len() >= 32
                || tx
                    .try_send(ipc::request(id, method, params.clone()))
                    .is_err()
            {
                self.notice = self.tr("Service busy", "Сервис занят").into();
            } else {
                self.pending.insert(id, (method, params));
                let timeout = if let Some(request) = change {
                    self.change = Some(request);
                    if method == "set_noise_mode" { 3 } else { 5 }
                } else {
                    30
                };
                cx.spawn(async move |this, cx| {
                    Timer::after(Duration::from_secs(timeout)).await;
                    let _ = this.update(cx, |s, cx| {
                        if let Some(c) = s.change.take_if(|c| c.id == id) {
                            s.pending.remove(&id);
                            s.notice = s.unconfirmed(&c);
                            cx.notify()
                        } else if let Some((method, _)) = s.pending.remove(&id) {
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
        self.product.metrics();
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
