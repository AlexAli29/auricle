use super::*;
use crate::design::*;
use crate::segments::{SegmentIcon, Segments};
use auricle_desktop::{
    device::{NOISE, PARTS, Position, batteries, headset, parts, placement},
    motion::*,
};

impl Shell {
    pub fn go(&mut self, i: usize, cx: &mut Context<Self>) {
        self.opts.page = i;
        self.drag = None;
        self.motion.preview = None;
        self.motion.hover = None;
        self.motion.pressed = None;
        if i == 2 {
            self.save(Job::Load)
        }
        self.confirm = false;
        self.edit = None;
        self.notice.clear();
        self.link_error.clear();
        if i == 5 {
            self.invoke("get_diagnostics", json!({}), cx)
        }
        cx.notify()
    }
    fn bar(&mut self, p: Palette, w: f32, cx: &mut Context<Self>) -> Div {
        let labels = if self.ru() {
            [
                "Наушники",
                "Аудио",
                "Пульс",
                "Профили",
                "Настройки",
                "Проверка",
                #[cfg(feature = "simulator")]
                "Симулятор",
            ]
        } else {
            [
                "Device",
                "Spatial",
                "Heart",
                "Profiles",
                "Settings",
                "Checks",
                #[cfg(feature = "simulator")]
                "Simulator",
            ]
        };
        let n = self.opts.page_count();
        let unit = (w - 10.) / n as f32;
        let i = self.opts.page;
        let mut bar = Segments::new("tab");
        for (idx, name) in PAGES.iter().enumerate().take(n) {
            let slot = col()
                .w(px(unit))
                .h_full()
                .justify_center()
                .items_center()
                .gap(px(3.))
                .child(SegmentIcon(name, 22.))
                .when(unit > 72., |el| {
                    el.child(
                        div()
                            .text_size(px(11.))
                            .line_height(px(13.))
                            .child(labels[idx]),
                    )
                });
            bar.push(
                slot,
                i == idx,
                cx.listener(move |s, _, _, cx| s.go(idx, cx)),
            );
        }
        bar.bar(w, 61., &mut self.motion, p, cx)
    }

    pub fn battery_row(&mut self, p: Palette, d: &Value, w: f32) -> Div {
        let small = w < 450.;
        let single = headset(d);
        let labels = if single {
            [self.tr("Headphones", "Наушники"), "", ""]
        } else if self.ru() {
            ["Левый", "Правый", "Кейс"]
        } else {
            ["Left", "Right", "Case"]
        };
        let pos = placement(d);
        let readings = batteries(d, d["connected"] == true);
        let combined = !single
            && pos[0] == pos[1]
            && readings[0].live
            && readings[1].live
            && readings[0].level == readings[1].level
            && readings[0].charging == readings[1].charging;
        let mut block = row().w_full().justify_around().flex_none().py(px(6.));
        for (i, b) in readings.into_iter().take(parts(d).len()).enumerate() {
            let target = b.level.unwrap_or(0) as f32;
            let amount = self.motion.value(PARTS[i], target, OBJECT).clamp(0., 100.);
            if combined && i == 1 {
                continue;
            }
            let color = if !b.live {
                p.muted
            } else if target
                <= self.settings["low_battery_threshold"]
                    .as_u64()
                    .unwrap_or(20) as f32
            {
                p.pink
            } else {
                p.green
            };
            let n = if self.opts.hud {
                39.
            } else if small {
                48.
            } else {
                56.
            };
            let label = if b.level.is_none() {
                "—".into()
            } else {
                format!("{target:.0}%")
            };
            let sub = if !b.live && b.level.is_some() {
                self.tr("Last seen", "Архив")
            } else if b.charging {
                self.tr("Charging", "Зарядка")
            } else if single {
                self.tr("Battery", "Заряд")
            } else if i == 2 {
                match d["lid"].as_str() {
                    Some("closed") => self.tr("Closed", "Закрыт"),
                    Some("open") => self.tr("Open", "Открыт"),
                    _ => "—",
                }
            } else {
                match pos[i] {
                    Position::Worn => self.tr("In ear", "В ухе"),
                    Position::Case => self.tr("In case", "В кейсе"),
                    Position::Out => self.tr("Out", "Снят"),
                    _ => "—",
                }
            };
            let ring = row()
                .w(px(n))
                .h(px(n))
                .justify_center()
                .relative()
                .child(
                    div()
                        .absolute()
                        .inset_0()
                        .child(ring(amount, color, p.track, n)),
                )
                .child(
                    div()
                        .text_size(px(if self.opts.hud { 11. } else { 14. }))
                        .font_weight(FontWeight::SEMIBOLD)
                        .child(label),
                );
            block = block.child(
                row()
                    .gap(px(if small { 5. } else { 10. }))
                    .opacity(if b.live { 1. } else { 0.7 })
                    .child(ring)
                    .child(
                        col()
                            .child(
                                row()
                                    .gap(px(2.))
                                    .text_size(px(if small { 12. } else { 14. }))
                                    .font_weight(FontWeight::MEDIUM)
                                    .child(if combined && i == 0 {
                                        self.tr("Earbuds", "Наушники")
                                    } else {
                                        labels[i]
                                    })
                                    .when(b.charging, |e| e.child(icon("bolt", 12., color))),
                            )
                            .when(!self.opts.hud, |e| {
                                e.child(p.description(sub).text_size(px(if small {
                                    11.
                                } else {
                                    13.
                                })))
                            }),
                    ),
            );
        }
        block
    }
    fn noise(&mut self, p: Palette, d: &Value, w: f32, cx: &mut Context<Self>) -> Div {
        let labels = if self.ru() {
            ["Выкл.", "Прозрачность", "Адаптивный", "Подавление"]
        } else {
            ["Off", "Transparency", "Adaptive", "Cancellation"]
        };
        let modes = NOISE
            .iter()
            .enumerate()
            .filter(|(_, k)| **k != "adaptive" || d["capabilities"]["adaptive_mode"] == true)
            .filter(|(_, k)| **k != "off" || d["settings"]["allow_off"] != "off")
            .collect::<Vec<_>>();
        let n = modes.len() as f32;
        let unit = (w - 10.) / n;
        let mut bar = Segments::new("listening-mode");
        for (idx, &k) in modes {
            let slot = col()
                .w(px(unit))
                .h_full()
                .items_center()
                .justify_center()
                .gap(px(5.))
                .child(SegmentIcon(k, 24.))
                .child(
                    div()
                        .text_size(px(if unit < 104. { 10. } else { 13. }))
                        .child(labels[idx]),
                );
            bar.push(
                slot,
                d["noise_mode"] == k,
                cx.listener(move |s, _, _, cx| s.invoke("set_noise_mode", json!({"mode":k}), cx)),
            );
        }
        bar.bar(w, 76., &mut self.motion, p, cx)
    }

    pub fn disclaimer(&self, p: Palette) -> Div {
        p.description(self.tr(
            "Auricle is independent of Apple. This is an unofficial app.",
            "Auricle — неофициальное приложение, не связанное с Apple.",
        ))
        .text_size(px(11.))
        .text_center()
    }
    pub fn overview_device(&self) -> Value {
        let mut d = self.device().clone();
        if let Some(candidate) = self.state["introductions"].as_array().and_then(|list| {
            list.iter().find(|item| {
                if self.opts.device.is_empty() {
                    d.is_null() && list.len() == 1
                } else {
                    item["address"] == self.opts.device
                }
            })
        }) {
            d = candidate.clone();
            d["connecting"] = json!(true);
            d["paired"] = json!(false);
        }
        if let Some(key) = d["address"].as_str().map(str::to_owned)
            && let Some(finish) = self.prefs["finishes"][&key].as_str()
        {
            d["finish"] = json!(finish);
        }
        d
    }
    fn overview(&mut self, p: Palette, w: f32, cx: &mut Context<Self>) -> Div {
        let mut d = self.overview_device();
        let quick = self.opts.quick;
        let hud = self.opts.hud;
        if hud && !d.is_null() {
            // Retain only the product identity for a cancelled introduction.
            // Old telemetry and connection status must never survive removal.
            if self.hud_identity["address"] != d["address"]
                || self.hud_identity["model_id"] != d["model_id"]
                || self.hud_identity["finish"] != d["finish"]
            {
                self.hud_identity = json!({
                    "address":d["address"], "name":d["name"], "model_id":d["model_id"],
                    "finish":d["finish"], "link":"unavailable",
                });
            }
        } else if hud {
            d = self.hud_identity.clone();
        }
        let mut page = col()
            .w_full()
            .items_center()
            .gap(px(if hud || quick { 6. } else { 12. }));
        if d.is_null() {
            if hud || self.sender.is_some() && self.state.is_null() {
                return page;
            }
            let offline = self.sender.is_none() && !self.opts.simulated();
            return page
                .pt(px(36.))
                .child(self.hero(p, &d, w.min(345.)))
                .child(
                    div()
                        .text_size(px(23.))
                        .font_weight(FontWeight::SEMIBOLD)
                        .child(if offline {
                            self.tr("Waiting for auricled", "Ожидание auricled")
                        } else {
                            self.tr("No paired AirPods", "Нет сопряжённых AirPods")
                        }),
                )
                .child(p.description(if offline {
                    "systemctl --user start auricled"
                } else {
                    self.tr(
                        "Pair your AirPods in Bluetooth settings.",
                        "Создайте пару в настройках Bluetooth.",
                    )
                }))
                .child(self.disclaimer(p))
                .when(offline, |el| {
                    el.child(
                        button(
                            "start",
                            self.tr("Start service", "Запустить службу"),
                            p,
                            true,
                        )
                        .on_click(cx.listener(|s, _, _, cx| {
                            s.command("systemctl", vec!["--user", "start", "auricled"], cx)
                        })),
                    )
                });
        }
        let connected = d["connected"] == true;
        let waiting = product::waiting(&d);
        let status = if self.opts.studio() && waiting {
            self.tr("Pairing preview", "Предпросмотр сопряжения")
        } else if d["paired"] == false && waiting {
            self.tr("Waiting for Bluetooth…", "Ожидание Bluetooth…")
        } else if d["link"] == "reconnecting" {
            self.tr("Reconnecting…", "Переподключение…")
        } else if d["link"] == "unavailable" {
            self.tr("Unavailable", "Недоступны")
        } else if d["link"] == "other" {
            self.tr("Another device", "Другое устройство")
        } else if d["activity"] == "playing" {
            self.tr("Playing", "Воспроизведение")
        } else if d["activity"] == "paused" {
            self.tr("Paused", "Пауза")
        } else if d["activity"] == "ringing" {
            self.tr("Incoming call", "Входящий звонок")
        } else if d["activity"] == "call" {
            self.tr("In a call", "Разговор")
        } else if d["connecting"] == true {
            self.tr("Connecting…", "Подключение…")
        } else if d["link"] == "lost" {
            self.tr("Signal lost", "Связь потеряна")
        } else if !connected {
            self.tr("Disconnected", "Отключены")
        } else if d["aap_connected"] != true {
            self.tr("Limited controls", "Ограниченное управление")
        } else {
            self.tr("Connected", "Подключены")
        };
        let name = d["name"]
            .as_str()
            .filter(|s| !s.is_empty())
            .unwrap_or("AirPods")
            .to_owned();
        let long = name.chars().count() as f32 * 16. > w;
        let title_size = if long {
            18.
        } else if hud || quick {
            22.
        } else {
            30.
        };
        if self.opts.studio() && !hud && !quick {
            page = page.pt(px(34.)).gap(px(20.));
        }
        page = page.child(
            col()
                .w_full()
                .items_center()
                .child(
                    div()
                        .w_full()
                        .text_center()
                        .when(hud, |el| el.truncate())
                        .text_size(px(title_size))
                        .line_height(px(title_size * 1.4))
                        .font_weight(FontWeight::SEMIBOLD)
                        .child(name),
                )
                .child(
                    row()
                        .gap(px(6.))
                        .child(div().size(px(7.)).rounded_full().bg(rgb(if connected {
                            p.green
                        } else if waiting {
                            p.blue
                        } else {
                            p.muted
                        })))
                        .child(p.description(status)),
                ),
        );
        if !quick || hud || waiting || self.opts.studio() {
            page = page.child(self.hero(p, &d, w.min(if hud { 260. } else { 410. })))
        }
        if waiting {
            if d["paired"] == false && !hud {
                page = page.child(
                    p.description(self.tr(
                        "Finish pairing in Bluetooth settings.",
                        "Завершите сопряжение в настройках Bluetooth.",
                    ))
                    .text_center(),
                );
            }
            #[cfg(feature = "simulator")]
            if self.opts.studio && !hud {
                page = page.child(self.studio_controls(&d, p, cx));
            }
            return page.child(self.disclaimer(p).mt(px(if hud { 0. } else { 10. })));
        }
        page = page.child(self.battery_row(p, &d, w));
        if hud || self.opts.replaying() {
            return page;
        }
        if d["aap_connected"] == true && d["capabilities"]["noise_control"] == true {
            page = page.child(self.noise(p, &d, w, cx));
        }
        let mut group = p.group();
        if quick && connected {
            group = group.child(
                p.item(
                    self.tr("System volume", "Громкость системы"),
                    row()
                        .gap(px(6.))
                        .child(button("quieter", "−", p, false).on_click(cx.listener(
                            |s, _, _, cx| {
                                s.command(
                                    "wpctl",
                                    vec!["set-volume", "@DEFAULT_AUDIO_SINK@", "5%-"],
                                    cx,
                                )
                            },
                        )))
                        .child(button("louder", "+", p, false).on_click(cx.listener(
                            |s, _, _, cx| {
                                s.command(
                                    "wpctl",
                                    vec!["set-volume", "-l", "1", "@DEFAULT_AUDIO_SINK@", "5%+"],
                                    cx,
                                )
                            },
                        ))),
                ),
            );
            if let Some(v) = self.settings["auto_pause"].as_bool() {
                group = group.child(self.switch(
                    "auto_pause",
                    self.tr("Auto-pause", "Автопауза"),
                    v,
                    false,
                    p,
                    cx,
                ))
            }
            if !headset(&d)
                && let Some(mic) = d["levels"]["microphone"].as_i64()
            {
                group = group.child(self.level(
                    "microphone",
                    self.tr("Microphone", "Микрофон"),
                    mic,
                    p,
                    cx,
                ))
            }
        }
        if self.state["spatial"]["available"] == true {
            let label = self.tr("Spatial Audio", "Пространственный звук");
            if quick {
                if self.state["spatial"].get("mode").is_some() {
                    group = group
                        .child(p.description(self.tr("Spatial Audio", "Пространственный звук")));
                }
                group = group.child(self.spatial_modes(p, cx))
            } else {
                let mode = self.spatial_name();
                group = group.child(
                    p.item(
                        label,
                        button("spatial-link", format!("{mode}  ›"), p, false)
                            .on_click(cx.listener(|s, _, _, cx| s.go(1, cx))),
                    ),
                )
            }
        }
        if d["aap_connected"] == true
            && let Some(v) = d["settings"]["conversation_awareness"].as_str()
        {
            group = group.child(self.switch(
                "conversation_awareness",
                self.tr("Conversation Awareness", "Распознавание разговора"),
                v == "on",
                true,
                p,
                cx,
            ))
        }
        if (quick && connected)
            || self.state["spatial"]["available"] == true
            || (d["aap_connected"] == true && d["settings"]["conversation_awareness"].is_string())
        {
            page = page.child(group);
        }
        if d["connecting"] != true {
            page = page.child(
                button(
                    "connection",
                    if connected {
                        self.tr("Disconnect", "Отключить")
                    } else {
                        self.tr("Connect", "Подключить")
                    },
                    p,
                    !connected,
                )
                .on_click(cx.listener(move |s, _, _, cx| {
                    s.invoke(
                        if connected {
                            "disconnect_device"
                        } else {
                            "connect_device"
                        },
                        json!({}),
                        cx,
                    )
                })),
            );
        }
        if quick {
            page = page.child(
                button(
                    "full",
                    self.tr("Open settings", "Открыть настройки"),
                    p,
                    false,
                )
                .on_click(cx.listener(|s, _, win, cx| {
                    s.opts.quick = false;
                    win.resize(size(px(620.), px(845.)));
                    s.go(4, cx)
                })),
            )
        }
        page
    }

    fn release(&mut self, _: &MouseUpEvent, _: &mut Window, cx: &mut Context<Self>) {
        self.drag = None;
        self.motion.preview = None;
        if self.motion.pressed.take().is_some() {
            cx.notify();
        }
    }

    fn key(&mut self, e: &KeyDownEvent, win: &mut Window, cx: &mut Context<Self>) {
        let key = &e.keystroke;
        #[cfg(feature = "simulator")]
        if self.opts.studio
            && self.edit.is_none()
            && !key.modifiers.control
            && self.studio_key(&key.key, cx)
        {
            return;
        }
        if let Some(value) = &mut self.edit {
            match key.key.as_str() {
                "escape" => self.edit = None,
                "backspace" => {
                    value.pop();
                }
                "enter" => self.finish_edit(cx),
                "v" if key.modifiers.control => {
                    if let Some(text) = cx.read_from_clipboard().and_then(|v| v.text()) {
                        value.push_str(text.trim())
                    }
                }
                _ => {
                    if let Some(c) = &key.key_char
                        && !key.modifiers.control
                        && value.len() + c.len() <= 128
                    {
                        value.push_str(c)
                    }
                }
            }
        } else if key.key == "escape" {
            win.remove_window()
        } else if key.modifiers.control
            && let Ok(i) = key.key.parse::<usize>()
            && (1..=self.opts.page_count()).contains(&i)
        {
            self.go(i - 1, cx);
        }
        cx.notify()
    }
}

impl Render for Shell {
    fn render(&mut self, win: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        if self.opts.bench {
            let now = Instant::now();
            if let Some(previous) = self.last_render.replace(now) {
                if self.motion.active && self.frames.len() < 50000 {
                    self.frames
                        .push(now.duration_since(previous).as_secs_f32() * 1000.)
                }
            } else {
                eprintln!(
                    "first_render_ms={:.2}",
                    self.launched.elapsed().as_secs_f32() * 1000.
                )
            }
        }
        let dark = match self.prefs["theme"].as_str() {
            Some("dark") => true,
            Some("light") => false,
            _ => matches!(
                win.appearance(),
                WindowAppearance::Dark | WindowAppearance::VibrantDark
            ),
        };
        let reduced = self.prefs["reduce"] == true;
        self.motion.begin(reduced);
        self.product.begin(win);
        let light = self
            .motion
            .value("light", if reduced { 0.35 } else { self.light }, TAB);
        let p = Palette::new(dark, self.prefs["solid"] == true, light);
        let width = f32::from(win.viewport_size().width);
        let w = (width - if width < 500. { 24. } else { 48. }).clamp(290., 570.);
        let panel = self.opts.hud || self.opts.quick;
        let mut shell = col()
            .size_full()
            .track_focus(&self.focus)
            .text_color(rgb(p.text))
            .text_size(px(15.))
            .line_height(px(21.))
            .on_key_down(cx.listener(Self::key))
            .items_center()
            .gap(px(if panel { 5. } else { 13. }))
            .on_mouse_up(MouseButton::Left, cx.listener(Self::release))
            .on_mouse_up_out(MouseButton::Left, cx.listener(Self::release))
            .on_mouse_move(cx.listener(move |s, e: &MouseMoveEvent, _, cx| {
                if s.prefs["solid"] != true && s.prefs["reduce"] != true {
                    let light = (f32::from(e.position.x) / width.max(1.)).clamp(0., 1.);
                    if (s.light - light).abs() > 0.005 {
                        s.light = light;
                        cx.notify()
                    }
                }
            }))
            .when(p.solid, |el| el.bg(rgb(p.base)))
            .when(!p.solid, |el| el.child(crate::glass::backdrop(p)));
        let mut head = row()
            .w(px(w))
            .h(px(if panel { 32. } else { 42. }))
            .pt(px(6.))
            .flex_none()
            .justify_between()
            .child(
                row()
                    .gap(px(7.))
                    .on_mouse_down(MouseButton::Left, |_, win, _| win.start_window_move())
                    .child(
                        div().size(px(24.)).child(
                            img(ImageSource::Resource(Resource::Embedded(
                                "brand.png".into(),
                            )))
                            .size_full(),
                        ),
                    )
                    .child(div().font_weight(FontWeight::SEMIBOLD).child("Auricle")),
            );
        #[cfg(feature = "simulator")]
        if self.opts.sim && !self.opts.demo {
            head = head.child(
                div()
                    .text_size(px(11.))
                    .font_weight(FontWeight::SEMIBOLD)
                    .text_color(rgb(p.blue))
                    .child(if self.opts.replaying() {
                        "SIM · REPLAY"
                    } else {
                        self.tr("SIMULATOR", "СИМУЛЯТОР")
                    }),
            )
        }
        if !self.opts.hud {
            head = head.child(
                row()
                    .gap(px(8.))
                    .when(
                        self.state["devices"].as_array().is_some_and(|ds| {
                            ds.len() > 1 || !ds.is_empty() && self.device().is_null()
                        }) && self.workout.start == 0
                            && !self.pending.values().any(|(m, _)| *m == "set_heart_rate"),
                        |el| {
                            el.child(
                                button("next-device", self.tr("Next device", "Сменить"), p, false)
                                    .on_click(cx.listener(|s, _, _, cx| {
                                        if let Some(ds) = s.state["devices"].as_array() {
                                            let i = ds
                                                .iter()
                                                .position(|d| d["address"] == s.device()["address"])
                                                .unwrap_or(ds.len() - 1);
                                            s.opts.device = ds[(i + 1) % ds.len()]["address"]
                                                .as_str()
                                                .unwrap_or("")
                                                .into();
                                            s.pose = Value::Null;
                                            s.audio = Value::Null;
                                            s.edit = None;
                                            s.link_error.clear();
                                            cx.notify();
                                        }
                                    })),
                            )
                        },
                    )
                    .child(
                        row()
                            .id("close")
                            .size(px(27.))
                            .justify_center()
                            .rounded_full()
                            .bg(rgb(p.track))
                            .cursor_pointer()
                            .hover(|s| s.bg(rgb(p.line)))
                            .child(icon("close", 17., p.muted))
                            .on_click(|_, w, _| w.remove_window()),
                    ),
            );
        }
        shell = shell.child(head);
        if !(panel || self.opts.studio() && self.opts.page == 0) {
            shell = shell.child(self.bar(p, w, cx))
        }
        let notice = if self.notice.is_empty() {
            &self.link_error
        } else {
            &self.notice
        };
        if !notice.is_empty() && !self.opts.hud {
            shell = shell.child(
                row()
                    .id("notice")
                    .w(px(w))
                    .px(px(14.))
                    .py(px(7.))
                    .bg(rgb(p.surface))
                    .rounded(px(13.))
                    .cursor_pointer()
                    .child(p.description(notice.clone()).flex_1())
                    .child(icon("close", 14., p.muted))
                    .on_click(cx.listener(|s, _, _, cx| {
                        s.notice.clear();
                        s.link_error.clear();
                        cx.notify()
                    })),
            );
        }
        let page = if panel { 0 } else { self.opts.page };
        let contents = match page {
            1 => self.spatial(p, cx),
            2 => self.fitness(p, win, cx),
            3 => self.profiles(p, cx),
            4 => self.settings_page(p, cx),
            5 => self.diagnostics(p, cx),
            #[cfg(feature = "simulator")]
            6 => self.simulation(p, cx),
            _ => self.overview(p, w, cx),
        };
        let t = self
            .motion
            .from("panel", 0., if self.closing { 0. } else { 1. }, TAB)
            .clamp(0., 1.);
        self.product.finish(win, self.opts.bench, self.launched);
        if self.motion.active {
            win.request_animation_frame()
        }
        shell
            .child(
                col()
                    .id(("scroll", page))
                    .w_full()
                    .flex_1()
                    .min_h_0()
                    .overflow_y_scroll()
                    .items_center()
                    .child(
                        div()
                            .w(px(w))
                            .flex_none()
                            .pb(px(22.))
                            .pt(px((1. - t) * 16.))
                            .child(contents),
                    ),
            )
            .opacity(
                if self.product.starting() || self.opts.hud && self.hud_identity.is_null() {
                    0.
                } else {
                    t
                },
            )
    }
}
