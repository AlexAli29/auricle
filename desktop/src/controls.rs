use super::*;
use auricle_desktop::{
    device::{headset, listening_modes, parts, supports_noise_mode},
    motion::*,
};
use design::*;
use segments::{Segments, switch_control};

const PROFILES: [&str; 7] = [
    "Music", "Cinema", "Gaming", "Calls", "Focus", "Workout", "Custom",
];
impl Shell {
    pub fn command(
        &mut self,
        program: &'static str,
        args: Vec<&'static str>,
        cx: &mut Context<Self>,
    ) {
        #[cfg(feature = "simulator")]
        if self.opts.simulated() {
            self.notice = self
                .tr(
                    "System commands are disabled in SIM",
                    "Системные команды отключены в SIM",
                )
                .into();
            cx.notify();
            return;
        }
        cx.spawn(async move |this, cx| {
            let result = cx
                .background_executor()
                .spawn(async move { std::process::Command::new(program).args(args).output() })
                .await;
            let _ = this.update(cx, |s, cx| {
                s.notice = match result {
                    Ok(out) if out.status.success() => String::new(),
                    Ok(out) => format!(
                        "{program}: {} {}",
                        out.status,
                        String::from_utf8_lossy(&out.stderr)
                    ),
                    Err(e) => e.to_string(),
                };
                cx.notify()
            });
        })
        .detach()
    }
    fn action(
        id: impl Into<SharedString>,
        title: impl Into<SharedString>,
        active: bool,
        method: &'static str,
        params: Value,
        p: Palette,
        cx: &Context<Self>,
    ) -> Stateful<Div> {
        button(id, title.into(), p, active)
            .on_click(cx.listener(move |s, _, _, cx| s.invoke(method, params.clone(), cx)))
    }
    pub fn switch(
        &mut self,
        k: &'static str,
        label: &'static str,
        v: bool,
        device: bool,
        p: Palette,
        cx: &Context<Self>,
    ) -> Div {
        let waiting = device && self.change.as_ref().is_some_and(|c| c.params["key"] == k);
        p.item(
            if waiting {
                format!("{label} …")
            } else {
                label.to_owned()
            },
            switch_control(&mut self.motion, k, v, !waiting, p, cx).on_click(cx.listener(
                move |s, _, _, cx| {
                    if device {
                        s.invoke("set_device_setting", json!({"key":k,"enabled":!v}), cx)
                    } else {
                        s.invoke("set_settings", json!({k:!v}), cx)
                    }
                },
            )),
        )
    }
    fn stepper(
        &self,
        key: &'static str,
        n: i64,
        range: (i64, i64, i64),
        p: Palette,
        cx: &Context<Self>,
    ) -> Div {
        let (min, max, step) = range;
        let change = |delta: i64| {
            let next = (n + delta).clamp(min, max);
            let (method, params) = match key {
                "low_battery_threshold" => ("set_settings", json!({key:next})),
                "intensity" => ("set_spatial_audio", json!({key:next})),
                "balance" => ("set_balance", json!({"balance":next})),
                "left" | "right" | "case" => {
                    ("charge", json!({"key":key,"field":"level","value":next}))
                }
                _ => ("set_device_level", json!({"key":key,"value":next})),
            };
            Self::action(
                format!("{key}{delta}"),
                if delta > 0 { "+" } else { "−" },
                false,
                method,
                params,
                p,
                cx,
            )
        };
        row()
            .gap(px(8.))
            .when(n > min, |el| el.child(change(-step)))
            .child(div().text_size(px(14.)).child(if key == "balance" {
                format!("{n:+}")
            } else if n < 0 {
                "—".into()
            } else {
                format!("{n}%")
            }))
            .when(n < max, |el| el.child(change(step)))
    }
    pub fn level(
        &mut self,
        k: &'static str,
        label: &'static str,
        n: i64,
        p: Palette,
        cx: &Context<Self>,
    ) -> Div {
        if k == "adaptive_strength"
            && self.device()["model_id"] == "pro-3"
            && matches!(n, 0 | 50 | 100)
        {
            let mut options = Segments::new(k);
            for value in [0, 50, 100] {
                options.action(
                    format!("{value}%"),
                    n == value,
                    "set_device_level",
                    json!({"key":k,"value":value}),
                    cx,
                );
            }
            return p.item(label, options.render(&mut self.motion, p, cx));
        }
        let titles = match k {
            "microphone" => {
                if self.ru() {
                    ["Авто", "Правый", "Левый"]
                } else {
                    ["Auto", "Right", "Left"]
                }
            }
            "hold_duration" => {
                if self.ru() {
                    ["Обычно", "Короче", "Кратко"]
                } else {
                    ["Default", "Shorter", "Shortest"]
                }
            }
            "press_speed" | "swipe_interval" => {
                if self.ru() {
                    ["Обычно", "Медленнее", "Медленно"]
                } else {
                    ["Default", "Slower", "Slowest"]
                }
            }
            _ => return p.item(label, self.stepper(k, n, (0, 100, 5), p, cx)),
        };
        let start = i64::from(k == "swipe_interval");
        let mut options = Segments::new(k);
        for (i, title) in titles.into_iter().enumerate() {
            let value = start + i as i64;
            options.action(
                title,
                n == value,
                "set_device_level",
                json!({"key":k,"value":value}),
                cx,
            );
        }
        row()
            .w_full()
            .flex_wrap()
            .justify_between()
            .py(px(6.))
            .gap(px(6.))
            .child(label)
            .child(options.render(&mut self.motion, p, cx))
    }
    fn preference(
        &mut self,
        k: &'static str,
        label: &'static str,
        p: Palette,
        cx: &Context<Self>,
    ) -> Div {
        let v = self.prefs[k] == true;
        p.item(
            label,
            switch_control(&mut self.motion, k, v, true, p, cx).on_click(cx.listener(
                move |s, _, win, cx| {
                    s.prefs[k] = json!(!v);
                    s.save(Job::Preferences(s.prefs.clone()));
                    if k == "solid" {
                        win.set_background_appearance(if v {
                            WindowBackgroundAppearance::Blurred
                        } else {
                            WindowBackgroundAppearance::Opaque
                        })
                    }
                    cx.notify()
                },
            )),
        )
    }
    fn choices(
        &mut self,
        key: &'static str,
        options: &[(&'static str, &'static str)],
        p: Palette,
        cx: &Context<Self>,
    ) -> Div {
        let mut group = Segments::new(key);
        for &(value, title) in options {
            let active = if key == "lang" {
                self.ru() == (value == "ru")
            } else {
                self.prefs[key].as_str().unwrap_or(if key == "position" {
                    "center"
                } else {
                    "system"
                }) == value
            };
            group.choice(
                title,
                active,
                cx.listener(move |s, _, _, cx| {
                    s.prefs[key] = json!(value);
                    s.save(Job::Preferences(s.prefs.clone()));
                    cx.notify()
                }),
            );
        }
        group.render(&mut self.motion, p, cx)
    }
    pub fn finish_edit(&mut self, cx: &mut Context<Self>) {
        if let Some(value) = self.edit.take() {
            let name = value.trim();
            if self.opts.page == 3 {
                self.profile_set("app", json!(name));
                cx.notify();
            } else if !name.is_empty() && name.len() <= 64 {
                self.invoke("rename_device", json!({"name":name}), cx)
            } else {
                self.notice = self
                    .tr("Name must be 1–64 bytes", "Имя должно занимать 1–64 байта")
                    .into()
            }
        }
    }
    fn editor(&self, title: &'static str, current: &str, p: Palette, cx: &Context<Self>) -> Div {
        if let Some(input) = &self.edit {
            row()
                .gap(px(8.))
                .py(px(8.))
                .child(
                    div()
                        .flex_1()
                        .truncate()
                        .bg(rgb(p.track))
                        .rounded(px(10.))
                        .p(px(8.))
                        .child(format!("{input}│")),
                )
                .child(
                    button("save", self.tr("Save", "Сохранить"), p, true)
                        .on_click(cx.listener(|s, _, _, cx| s.finish_edit(cx))),
                )
                .child(
                    button("cancel", self.tr("Cancel", "Отмена"), p, false).on_click(cx.listener(
                        |s, _, _, cx| {
                            s.edit = None;
                            cx.notify()
                        },
                    )),
                )
        } else {
            let value = current.to_owned();
            p.item(
                title,
                button(
                    "edit",
                    div().max_w(px(164.)).truncate().child(format!(
                        "{}  ›",
                        if current.is_empty() {
                            self.tr("Edit", "Изменить")
                        } else {
                            current
                        }
                    )),
                    p,
                    false,
                )
                .on_click(cx.listener(move |s, _, _, cx| {
                    s.edit = Some(value.clone());
                    cx.notify()
                })),
            )
        }
    }
    pub fn settings_page(&mut self, p: Palette, cx: &mut Context<Self>) -> Div {
        let mut page = col()
            .gap(px(11.))
            .child(p.heading(self.tr("Appearance", "Оформление")));
        let themes = [
            ("system", self.tr("Auto", "Авто")),
            ("light", self.tr("Light", "Светлая")),
            ("dark", self.tr("Dark", "Тёмная")),
        ];
        page = page.child(
            p.group()
                .child(p.item(
                    self.tr("Theme", "Тема"),
                    self.choices("theme", &themes, p, cx),
                ))
                .child(p.item(
                    self.tr("Language", "Язык"),
                    self.choices("lang", &[("en", "English"), ("ru", "Русский")], p, cx),
                ))
                .child(self.preference(
                    "reduce",
                    self.tr("Reduce motion", "Меньше движения"),
                    p,
                    cx,
                ))
                .child(self.preference(
                    "solid",
                    self.tr("Reduce transparency", "Меньше прозрачности"),
                    p,
                    cx,
                ))
                .child(self.preference(
                    "hud",
                    self.tr(
                        "Connection HUD · auricle-agent",
                        "Панель подключения · auricle-agent",
                    ),
                    p,
                    cx,
                )),
        );
        let model = auricle_desktop::studio::Model::for_device(&self.overview_device());
        if !model.options().is_empty()
            && let Some(address) = self.device()["address"].as_str().map(str::to_owned)
        {
            let selected = model.finish;
            let label = if selected.is_empty() {
                self.tr("Unspecified", "Не указан")
            } else {
                selected
            };
            let next = model
                .options()
                .iter()
                .position(|s| *s == selected)
                .map_or(0, |i| i + 1);
            page = page.child(p.group().child(p.item(
                if model.art == "max" {
                    self.tr("Headphone color", "Цвет наушников")
                } else {
                    self.tr("Charging case", "Зарядный кейс")
                },
                button("appearance", format!("{label}  ›"), p, false).on_click(cx.listener(
                    move |s, _, _, cx| {
                        s.prefs["finishes"][&address] = json!(model.options().get(next));
                        s.save(Job::Preferences(s.prefs.clone()));
                        cx.notify();
                    },
                )),
            )));
        }
        if self.prefs["hud"] == true {
            let mut outputs = Segments::new("displays");
            let list = cx.displays();
            for (i, out) in list.iter().enumerate() {
                if let Ok(id) = out.uuid() {
                    let id = id.to_string();
                    outputs.choice(
                        format!("{}", i + 1),
                        self.prefs["display"] == id,
                        cx.listener(move |s, _, _, cx| {
                            s.prefs["display"] = json!(id);
                            s.save(Job::Preferences(s.prefs.clone()));
                            cx.notify()
                        }),
                    );
                }
            }
            let options = [
                ("top", self.tr("Top", "Верх")),
                ("center", self.tr("Center", "Центр")),
                ("bottom", self.tr("Bottom", "Низ")),
            ];
            page = page.child(
                p.group()
                    .child(p.item(
                        self.tr("Position", "Позиция"),
                        self.choices("position", &options, p, cx),
                    ))
                    .when(list.len() > 1, |el| {
                        el.child(p.item(
                            self.tr("Display", "Монитор"),
                            outputs.render(&mut self.motion, p, cx),
                        ))
                    })
                    .child(p.description(self.tr(
                        "Wayland may override placement and focus.",
                        "В Wayland размещение и фокус определяет композитор.",
                    ))),
            );
        }
        let d = self.device().clone();
        if d["aap_connected"] == true {
            let mut group = p.group().child(self.editor(
                self.tr("Name", "Имя"),
                d["name"].as_str().unwrap_or(""),
                p,
                cx,
            ));
            for (k, en, ru) in [
                (
                    "ear_detection",
                    "Automatic ear detection",
                    "Автообнаружение уха",
                ),
                (
                    "one_bud_anc",
                    "ANC with one earbud",
                    "Шумоподавление с одним наушником",
                ),
                (
                    "conversation_awareness",
                    "Conversation Awareness",
                    "Распознавание разговора",
                ),
                (
                    "adaptive_volume",
                    "Personalized volume",
                    "Персональная громкость",
                ),
                ("volume_swipe", "Volume swipe", "Регулировка свайпом"),
                ("allow_off", "Allow Off mode", "Разрешить режим «Выкл.»"),
                (
                    "optimized_charging",
                    "Optimized charging",
                    "Оптимизированная зарядка",
                ),
                ("sleep_detection", "Sleep detection", "Обнаружение сна"),
                (
                    "mute_on_single_press",
                    "Press once to mute calls",
                    "Одно нажатие для отключения микрофона",
                ),
            ] {
                if headset(&d) && matches!(k, "one_bud_anc" | "volume_swipe") {
                    continue;
                }
                if let Some(v @ ("on" | "off")) = d["settings"][k].as_str() {
                    let title = if headset(&d) && k == "ear_detection" {
                        self.tr("Automatic head detection", "Автообнаружение головы")
                    } else {
                        self.tr(en, ru)
                    };
                    group = group.child(self.switch(k, title, v == "on", true, p, cx))
                }
            }
            for (k, en, ru) in [
                ("tone_volume", "Tone volume", "Громкость сигналов"),
                ("adaptive_strength", "Adaptive Audio", "Адаптивное аудио"),
                ("microphone", "Microphone", "Микрофон"),
                ("press_speed", "Press speed", "Скорость нажатий"),
                ("hold_duration", "Hold duration", "Длительность удержания"),
                ("swipe_interval", "Swipe interval", "Интервал свайпа"),
            ] {
                if headset(&d) && matches!(k, "microphone" | "swipe_interval") {
                    continue;
                }
                if let Some(n) = d["levels"][k].as_i64() {
                    group = group.child(self.level(k, self.tr(en, ru), n, p, cx))
                }
            }
            if let Some(bits) = d["levels"]["listening_modes"].as_u64() {
                group = group.child(p.description(self.tr(
                    "Press and hold · at least two modes",
                    "Удержание · минимум два режима",
                )));
                // Never send hidden modes back in an edited press-and-hold cycle.
                let bits = bits & listening_modes(&d).fold(0, |mask, (_, bit)| mask | bit);
                for (k, bit) in listening_modes(&d) {
                    let value = bits ^ bit;
                    let enabled = value.count_ones() >= 2;
                    let ctrl = switch_control(
                        &mut self.motion,
                        &format!("cycle-{k}"),
                        bits & bit != 0,
                        enabled,
                        p,
                        cx,
                    );
                    group = group.child(p.item(
                        self.mode_label(k),
                        ctrl.when(enabled, |el| {
                            el.on_click(cx.listener(move |s, _, _, cx| {
                                s.invoke(
                                    "set_device_level",
                                    json!({"key":"listening_modes","value":value}),
                                    cx,
                                )
                            }))
                        }),
                    ));
                }
            }
            page = page.child(p.heading("AirPods")).child(group)
        }
        if self.settings.is_object() {
            let mut group = p.group();
            if d["connected"] == true {
                let mut audio = Segments::new("audio-profile");
                for k in ["a2dp", "hfp"] {
                    audio.action(
                        k.to_uppercase(),
                        d["audio_profile"] == k,
                        "set_audio_profile",
                        json!({"profile":k}),
                        cx,
                    );
                }
                group = group.child(p.item(
                    self.tr("Audio profile", "Аудиопрофиль"),
                    audio.render(&mut self.motion, p, cx),
                ));
                group = group.child(p.item(
                    self.tr("Codec and balance", "Кодек и баланс"),
                    Self::action(
                        "read-audio",
                        self.tr("Read", "Запросить"),
                        false,
                        "get_audio_controls",
                        json!({}),
                        p,
                        cx,
                    ),
                ));
                if let Some(codecs) = self.audio["codecs"].as_array() {
                    let mut choices = Segments::new("codec");
                    for codec in codecs.iter().filter_map(Value::as_str) {
                        choices.action(
                            codec.to_owned(),
                            self.audio["codec"] == codec,
                            "set_audio_codec",
                            json!({"codec":codec}),
                            cx,
                        );
                    }
                    if codecs.is_empty() && self.audio["balance"].is_null() {
                        group = group.child(p.description(
                            self.tr("No stereo output available", "Стереовыход недоступен"),
                        ))
                    } else if !codecs.is_empty() {
                        group = group.child(choices.render(&mut self.motion, p, cx).my(px(5.)));
                    }
                }
                if let Some(balance) = self.audio["balance"].as_i64() {
                    group = group.child(p.item(
                        self.tr("Left / right", "Левый / правый"),
                        self.stepper("balance", balance, (-100, 100, 10), p, cx),
                    ));
                }
            }
            for (k, en, ru) in [
                ("auto_connect", "Auto-connect", "Автоподключение"),
                ("auto_pause", "Auto-pause", "Автопауза"),
                (
                    "auto_resume",
                    "Resume after auto-pause",
                    "Возобновление после автопаузы",
                ),
                (
                    "pause_on_single_ear",
                    "Pause when one earbud is removed",
                    "Пауза при снятии одного наушника",
                ),
                (
                    "notify_connect",
                    "Connection notification",
                    "Уведомление при подключении",
                ),
                (
                    "notify_low_battery",
                    "Low battery notification",
                    "Уведомление о низком заряде",
                ),
                (
                    "fast_updates",
                    "BLE scan · restart service",
                    "Сканирование BLE · перезапуск службы",
                ),
                (
                    "tray_enabled",
                    "Tray icon · restart service",
                    "Значок в трее · перезапуск службы",
                ),
            ] {
                if headset(&d) && k == "pause_on_single_ear" {
                    continue;
                }
                if let Some(v) = self.settings[k].as_bool() {
                    group = group.child(self.switch(k, self.tr(en, ru), v, false, p, cx))
                }
            }
            if let Some(n) = self.settings["low_battery_threshold"].as_i64() {
                group = group.child(p.item(
                    self.tr("Threshold", "Порог"),
                    self.stepper("low_battery_threshold", n, (5, 50, 5), p, cx),
                ))
            }
            group = group.child(self.preference(
                "battery_history",
                self.tr(
                    "Battery history · auricle-agent",
                    "История заряда · auricle-agent",
                ),
                p,
                cx,
            ));
            page = page.child(p.heading("Linux")).child(group)
        }
        page.child(self.disclaimer(p).mt(px(8.)))
    }
    pub fn load_battery(&mut self, cx: &mut Context<Self>) {
        if self.opts.simulated() || self.prefs["battery_history"] != true {
            return;
        }
        cx.spawn(async move |this, cx| {
            let result = cx
                .background_executor()
                .spawn(async { history::read(&history::directory().join("battery.json")) })
                .await;
            let _ = this.update(cx, |s, cx| {
                match result {
                    Ok(v) => s.battery = v,
                    Err(e) => s.notice = e.to_string(),
                }
                cx.notify()
            });
        })
        .detach()
    }
    pub fn diagnostics(&self, p: Palette, cx: &Context<Self>) -> Div {
        let mut page = col()
            .gap(px(12.))
            .child(p.heading(self.tr("Diagnostics", "Диагностика")));
        let d = self.device();
        let mut group = p.group();
        for (k, label) in [
            ("model", self.tr("Model", "Модель")),
            ("model_number", "ID"),
            ("firmware", self.tr("Firmware", "Прошивка")),
            ("audio_profile", self.tr("Profile", "Профиль")),
        ] {
            if let Some(v) = d[k].as_str() {
                group = group.child(p.item(label, p.description(v.to_owned())))
            }
        }
        group = group
            .child(
                p.item(
                    "auricled",
                    p.description(
                        self.state["daemon_version"]
                            .as_str()
                            .unwrap_or("—")
                            .to_owned(),
                    ),
                ),
            )
            .child(p.item(
                "AAP",
                p.description(if d["aap_connected"] == true {
                    "●"
                } else {
                    "—"
                }),
            ));
        page = page.child(group);
        if self.prefs["battery_history"] == true
            && let Some(a) = d["address"].as_str()
        {
            let h = &self.battery[a];
            let mut data = p.group().gap(px(7.));
            for (&part, label) in parts(d).iter().zip([
                if headset(d) {
                    self.tr("Headphones", "Наушники")
                } else {
                    self.tr("Left", "Левый")
                },
                self.tr("Right", "Правый"),
                self.tr("Case", "Кейс"),
            ]) {
                if let Some(rows) = h[part].as_array()
                    && let Some(last) = rows.last()
                {
                    let remaining = h["remaining_minutes"][part].as_u64().filter(|_| {
                        d["aap_connected"] == true
                            && d["battery"][part]["present"] == true
                            && d["battery"][part]["level"] == last[1]
                            && d["battery"][part]["charging"] == false
                            && last[0]
                                .as_u64()
                                .is_some_and(|t| now_ms().abs_diff(t) < 900000)
                    });
                    let estimate = remaining.map_or(String::new(), |m| {
                        format!(" ≈ {m} {}", self.tr("min", "мин"))
                    });
                    let readings = rows
                        .iter()
                        .rev()
                        .take(7)
                        .collect::<Vec<_>>()
                        .into_iter()
                        .rev()
                        .filter_map(|v| v[1].as_u64())
                        .map(|n| n.to_string())
                        .collect::<Vec<_>>()
                        .join(" › ");
                    data = data.child(p.item(
                        format!("{label}{estimate}"),
                        p.description(format!("{readings} %")),
                    ));
                }
            }
            page = page
                .child(p.heading(self.tr("Recent battery readings", "Последние показания заряда")))
                .child(data.child(p.description(self.tr(
                    "Estimates need recent discharge data.",
                    "Для оценки времени нужны свежие данные о разряде.",
                ))));
        }
        if let Some(rows) = self.checks.as_array() {
            let mut list = p.group();
            for item in rows {
                let color = match item["status"].as_str() {
                    Some("ok") => p.green,
                    Some("warn") => 0xdd8a12,
                    _ => p.pink,
                };
                list = list.child(
                    col()
                        .py(px(9.))
                        .gap(px(4.))
                        .child(
                            row()
                                .gap(px(9.))
                                .child(div().size(px(8.)).rounded_full().bg(rgb(color)))
                                .child(item["title"].as_str().unwrap_or("").to_owned()),
                        )
                        .child(p.description(item["detail"].as_str().unwrap_or("").to_owned())),
                );
            }
            page = page.child(list)
        }
        if self.opts.simulated() || self.sender.is_some() {
            let mut actions = row().gap(px(8.)).child(Self::action(
                "refresh",
                self.tr("Refresh", "Обновить"),
                true,
                "get_diagnostics",
                json!({}),
                p,
                cx,
            ));
            if self.checks.is_array() {
                actions = actions.child(
                    button("copy", self.tr("Copy", "Копировать"), p, false).on_click(cx.listener(
                        |s, _, _, cx| {
                            cx.write_to_clipboard(ClipboardItem::new_string(s.checks.to_string()))
                        },
                    )),
                )
            }
            page = page.child(actions)
        }
        page
    }
    pub(super) fn mode_label(&self, k: &str) -> &'static str {
        match k {
            "off" => self.tr("Off", "Выкл."),
            "anc" => self.tr("Cancellation", "Подавление"),
            "adaptive" => self.tr("Adaptive", "Адаптивный"),
            "transparency" => self.tr("Transparency", "Прозрачность"),
            _ => self.tr("Unchanged", "Без изменений"),
        }
    }
    fn profile_set(&mut self, k: &str, v: Value) {
        let a = self.device()["address"]
            .as_str()
            .unwrap_or_default()
            .to_owned();
        self.prefs["profiles"][a][PROFILES[self.profile]][k] = v;
        self.save(Job::Preferences(self.prefs.clone()))
    }
    pub fn profiles(&mut self, p: Palette, cx: &Context<Self>) -> Div {
        let mut page = col()
            .gap(px(14.))
            .child(p.heading(self.tr("Listening profiles", "Профили прослушивания")));
        let Some(a) = self.device()["address"].as_str() else {
            return page.child(p.description(self.tr(
                "Pair AirPods to configure profiles.",
                "Создайте пару с AirPods для настройки профилей.",
            )));
        };
        let mut tabs = Segments::new("profiles");
        for (i, &k) in PROFILES.iter().enumerate() {
            let title = if self.ru() {
                [
                    "Музыка",
                    "Кино",
                    "Игры",
                    "Звонки",
                    "Фокус",
                    "Тренировка",
                    "Свой",
                ][i]
            } else {
                k
            };
            tabs.choice(
                title,
                self.profile == i,
                cx.listener(move |s, _, _, cx| {
                    s.profile = i;
                    s.edit = None;
                    cx.notify()
                }),
            );
        }
        let config = &self.prefs["profiles"][a][PROFILES[self.profile]];
        let noise = config["noise"].as_str().unwrap_or("").to_owned();
        let noise_available = noise.is_empty() || supports_noise_mode(self.device(), &noise);
        let profile = config["profile"].as_str().unwrap_or("").to_owned();
        let auto = config["auto"] == true;
        let mut group = p.group();
        for (key, curr, values) in [
            (
                "noise",
                noise.clone(),
                std::iter::once("")
                    .chain(listening_modes(self.device()).map(|(mode, _)| mode))
                    .collect(),
            ),
            ("profile", profile.clone(), vec!["", "a2dp", "hfp"]),
        ] {
            if key == "noise" && self.device()["capabilities"]["noise_control"] != true {
                continue;
            }
            let mut row = Segments::new(key);
            for k in values {
                let label = if k == "a2dp" || k == "hfp" {
                    k.to_uppercase()
                } else {
                    self.mode_label(k).into()
                };
                row.choice(
                    label,
                    k == curr,
                    cx.listener(move |s, _, _, cx| {
                        s.profile_set(key, json!(k));
                        cx.notify()
                    }),
                );
            }
            group = group.child(row.render(&mut self.motion, p, cx).my(px(6.)));
        }
        group = group
            .child(self.editor(
                self.tr("App executable", "Приложение"),
                config["app"].as_str().unwrap_or(""),
                p,
                cx,
            ))
            .child(p.item(
                self.tr(
                    "Auto-apply · auricle-agent",
                    "Автоприменение · auricle-agent",
                ),
                switch_control(&mut self.motion, "profile-auto", auto, true, p, cx).on_click(
                    cx.listener(move |s, _, _, cx| {
                        s.profile_set("auto", json!(!auto));
                        cx.notify()
                    }),
                ),
            ));
        page = page.child(tabs.render(&mut self.motion,p,cx)).child(group).child(p.description(self.tr(
            "Choose an app by executable name, e.g. vlc. Music, Cinema, Gaming and Calls also match stream roles when empty.",
            "Укажите имя процесса, например vlc. Без имени музыка, кино, игры и звонки определяются по роли аудиопотока.",
        )));
        if !noise_available && self.device()["aap_connected"] == true {
            page = page.child(p.description(self.tr(
                "The saved listening mode is unavailable. Choose another mode or select Unchanged.",
                "Сохранённый режим недоступен. Выберите другой режим или «Без изменений».",
            )));
        } else if noise_available
            && (!noise.is_empty() || !profile.is_empty())
            && self.device()["connected"] == true
        {
            page = page.child(
                button("apply", self.tr("Apply now", "Применить"), p, true).on_click(cx.listener(
                    move |s, _, _, cx| {
                        if !noise.is_empty() {
                            s.invoke("set_noise_mode", json!({"mode":noise}), cx)
                        }
                        if !profile.is_empty() {
                            s.invoke("set_audio_profile", json!({"profile":profile}), cx)
                        }
                    },
                )),
            )
        }
        page
    }
}

impl Shell {
    pub fn spatial_name(&self) -> &'static str {
        let s = &self.state["spatial"];
        if s["enabled"] != true {
            self.tr("Off", "Выкл.")
        } else if s["active"] != true {
            self.tr("Inactive", "Неактивно")
        } else if s["mode"] == "tracked" && s["tracking"] == true {
            self.tr("Tracked", "С движением")
        } else if s["mode"] == "tracked" {
            self.tr("Calibrate", "Калибровка")
        } else {
            self.tr("Fixed", "Фикс.")
        }
    }
    pub fn spatial_modes(&mut self, p: Palette, cx: &Context<Self>) -> Div {
        let s = &self.state["spatial"];
        let mut choices = Segments::new("spatial-modes");
        if s.get("mode").is_none() {
            let on = s["enabled"] == true;
            return p.item(
                self.tr("Spatial Audio", "Пространственный звук"),
                switch_control(&mut self.motion, "spatial-legacy", on, true, p, cx).on_click(
                    cx.listener(move |s, _, _, cx| {
                        s.invoke("set_spatial_audio", json!({"enabled":!on}), cx)
                    }),
                ),
            );
        }
        for (k, en, ru) in [
            ("off", "Off", "Выкл."),
            ("fixed", "Fixed", "Фикс."),
            ("tracked", "Head tracked", "С движением"),
        ] {
            if k == "tracked"
                && (self.device()["capabilities"]["head_tracking"] != true
                    || self.device()["aap_connected"] != true)
            {
                continue;
            }
            choices.action(
                self.tr(en, ru),
                s["mode"] == k,
                "set_spatial_audio",
                json!({"enabled":k!="off","mode":k, "auto_route":k!="off"}),
                cx,
            );
        }
        choices.render(&mut self.motion, p, cx).my(px(5.))
    }
    fn calibration_guide(&self, stage: &str, p: Palette, cx: &Context<Self>) -> Div {
        let (hint, action) = match stage {
            "ready" => (
                self.tr(
                    "Face the screen and start calibration.",
                    "Смотрите прямо на экран и начните калибровку.",
                ),
                Some(("guided", self.tr("Calibrate", "Калибровать"))),
            ),
            "turn" => (
                self.tr(
                    "Turn left about 45° and pause.",
                    "Поверните голову влево на 45° и замрите на секунду.",
                ),
                None,
            ),
            "return" => (
                self.tr(
                    "Face the screen again and pause.",
                    "Снова посмотрите на экран и замрите на секунду.",
                ),
                None,
            ),
            "calibrated" => (
                self.tr("Head tracking active", "Отслеживание головы работает"),
                Some(("center", self.tr("Recenter", "В центр"))),
            ),
            _ => (
                self.tr(
                    "Waiting for motion. Keep both earbuds in.",
                    "Ждём данные о движении. Наденьте оба наушника.",
                ),
                Some(("retry", self.tr("Retry", "Повторить"))),
            ),
        };
        let mut group = col().items_center().gap(px(6.)).child(p.description(hint));
        if let Some((key, label)) = action {
            let (method, params) = if key == "retry" {
                ("set_spatial_audio", json!({"mode":"tracked"}))
            } else {
                ("spatial_calibrate", json!({"action":key}))
            };
            group = group.child(Self::action(
                key,
                label,
                key == "guided",
                method,
                params,
                p,
                cx,
            ));
        }
        group
    }

    pub fn spatial(&mut self, p: Palette, cx: &Context<Self>) -> Div {
        let s = &self.state["spatial"];
        let mut page = col()
            .gap(px(10.))
            .items_center()
            .child(p.heading(self.tr("Spatial Audio", "Пространственный звук")));
        if s["available"] != true || s["reason"].is_string() {
            page = page.child(
                p.group()
                    .child(
                        p.description(
                            s["reason"]
                                .as_str()
                                .unwrap_or(self.tr("Waiting for auricled", "Ожидание auricled"))
                                .to_owned(),
                        ),
                    )
                    .child(p.description(s["fix"].as_str().unwrap_or("").to_owned())),
            );
            if s["available"] != true && s["enabled"] != true {
                return page;
            }
        }
        let owner = s["address"].is_string() && s["address"] == self.device()["address"];
        let tracked = s["mode"] == "tracked" && (owner || self.opts.simulated());
        let simulated = tracked && self.opts.simulated() && !self.opts.replaying();
        let receiving = tracked
            && self.pose["address"] == self.device()["address"]
            && self.pose["queue_ms"].as_f64().unwrap_or(0.) < 160.
            && self
                .pose_time
                .is_some_and(|time| time.elapsed() < Duration::from_millis(160));
        let fresh = receiving && self.pose["calibrated"] == true;
        // Ensure the timeout can settle back to Fixed even when packets stop.
        self.motion.active |= receiving;
        let angle = |k: &str| {
            if fresh {
                self.pose[k].as_f64().unwrap_or_default() as f32
            } else {
                0.
            }
        };
        let target = if simulated && self.prefs["reduce"] != true {
            self.motion.active = true;
            45. * (self.launched.elapsed().as_secs_f32() * 1.4).sin()
        } else {
            angle("yaw")
        };
        let yaw = self.motion.value("yaw", target, CONTROL);
        let pitch = self.motion.value("pitch", angle("pitch"), CONTROL);
        let roll = self.motion.value("roll", angle("roll"), CONTROL);
        let channels = match s["layout"].as_str() {
            Some("7.1") => 7,
            Some("5.1") => 5,
            _ => 2,
        };
        page = page
            .child(field(-yaw, pitch, roll, p, channels))
            .child(self.spatial_modes(p, cx));
        let s = &self.state["spatial"];
        if tracked && s["active"] == true && !self.opts.simulated() && s["calibration"].is_string()
        {
            let stage = if receiving {
                self.pose["calibration"].as_str().unwrap_or("waiting")
            } else {
                "waiting"
            };
            page = page.child(self.calibration_guide(stage, p, cx));
        } else if tracked {
            let status = if fresh || simulated {
                format!("Yaw {yaw:.0}°    Pitch {pitch:.0}°    Roll {roll:.0}°")
            } else {
                self.tr(
                    "Fixed · waiting for calibrated motion",
                    "Фиксировано · ожидаем калибровку и данные",
                )
                .into()
            };
            page = page.child(p.description(status));
            if !self.opts.simulated() && s["active"] == true {
                let mut steps = row().gap(px(6.)).flex_wrap().py(px(7.));
                for (k, en, ru) in [
                    ("start", "1 · Face screen", "1 · Прямо"),
                    ("left", "2 · Turn left", "2 · Влево"),
                    ("center", "3 · Recenter", "3 · В центр"),
                ] {
                    steps = steps.child(Self::action(
                        k,
                        self.tr(en, ru),
                        false,
                        "spatial_calibrate",
                        json!({"action":k}),
                        p,
                        cx,
                    ))
                }
                page=page.child(p.description(self.tr("Press in each position. Turn left 30–90°, then face the screen again.","Нажимайте в каждой позиции. Повернитесь влево на 30–90° и вернитесь к экрану."))).child(steps);
            }
        }
        if let Some(n) = s["intensity"].as_i64() {
            let mut group = p.group().child(p.item(
                self.tr("Intensity", "Интенсивность"),
                self.stepper("intensity", n, (0, 100, 10), p, cx),
            ));
            let mut layouts = Segments::new("spatial-layout");
            for k in ["stereo", "5.1", "7.1"] {
                layouts.action(
                    k,
                    s["layout"] == k,
                    "set_spatial_audio",
                    json!({"layout":k}),
                    cx,
                );
            }
            group = group.child(p.item(
                self.tr("Input", "Вход"),
                layouts.render(&mut self.motion, p, cx),
            ));
            if let Some(profiles) = s["profiles"].as_array() {
                let mut choices = Segments::new("hrtf");
                for name in profiles.iter().filter_map(Value::as_str) {
                    choices.action(
                        name.to_owned(),
                        s["hrtf"] == name,
                        "set_spatial_audio",
                        json!({"hrtf":name}),
                        cx,
                    );
                }
                group = group.child(p.item("HRTF", choices.render(&mut self.motion, p, cx)));
            }
            if let Some(bands) = s["eq"].as_array().filter(|b| b.len() == 3) {
                group = group.child(p.description(self.tr(
                    "Equalizer · virtual output",
                    "Эквалайзер · виртуальный выход",
                )));
                let mut equalizer = row()
                    .w_full()
                    .justify_between()
                    .flex_wrap()
                    .gap(px(8.))
                    .py(px(8.));
                for (idx, freq) in ["100 Hz", "1 kHz", "8 kHz"].into_iter().enumerate() {
                    let Some(value) = bands[idx].as_i64() else {
                        continue;
                    };
                    let adjust = |delta: i64| {
                        let mut values = bands.clone();
                        values[idx] = json!(value + delta);
                        Self::action(
                            format!("eq-{idx}-{delta}"),
                            if delta < 0 { "−" } else { "+" },
                            false,
                            "set_spatial_audio",
                            json!({"eq":values}),
                            p,
                            cx,
                        )
                    };
                    equalizer = equalizer.child(
                        col()
                            .gap(px(5.))
                            .items_center()
                            .child(p.description(freq))
                            .child(
                                row()
                                    .gap(px(6.))
                                    .when(value > -6, |el| el.child(adjust(-1)))
                                    .child(format!("{value:+} dB"))
                                    .when(value < 6, |el| el.child(adjust(1))),
                            ),
                    );
                }
                group = group.child(equalizer);
            }
            page = page.child(group);
        }
        if s["active"] == true && !self.opts.simulated() {
            page = page.child(p.description(if s["default_output"] == true {
                self.tr(
                    "System output · Auricle Spatial Audio",
                    "Выход системы · Auricle Spatial Audio",
                )
            } else {
                self.tr(
                    "Select Auricle Spatial Audio in sound settings.",
                    "В настройках звука выберите выход Auricle Spatial Audio.",
                )
            }));
            if s.get("mode").is_some() && owner {
                let mut tests = row().gap(px(6.)).flex_wrap();
                for (k, en, ru) in [
                    ("left", "Left", "Слева"),
                    ("right", "Right", "Справа"),
                    ("demo", "Demo", "Демо"),
                    ("ab", "A/B", "A/B"),
                ] {
                    tests = tests.child(Self::action(
                        format!("test-{k}"),
                        self.tr(en, ru),
                        false,
                        "spatial_test",
                        json!({"kind":k}),
                        p,
                        cx,
                    ));
                }
                page = page.child(tests)
            }
        }
        page
    }

    pub fn fitness(&mut self, p: Palette, win: &mut Window, cx: &Context<Self>) -> Div {
        let mut page = col()
            .gap(px(14.))
            .items_center()
            .child(p.heading(self.tr("Heart rate", "Пульс")));
        let w = &self.workout;
        let now = now_ms();
        let running = w.start != 0;
        let live = w.live(now);
        let beat = if let Some(bpm) = live
            && self.prefs["reduce"] != true
        {
            win.request_animation_frame();
            let stamp = Instant::now();
            if let Some(last) = self.beat_at.replace(stamp) {
                self.beat_phase = (self.beat_phase
                    + stamp.duration_since(last).as_secs_f32() * bpm as f32 / 60.)
                    .fract();
            }
            (1. - self.beat_phase * 3.).max(0.).powi(2)
        } else {
            self.beat_at = None;
            0.
        };
        let current = if let Some(v) = live {
            format!("{:.0}", self.motion.value("bpm", v as f32, CONTROL))
        } else {
            "—".into()
        };
        let signal = if !running {
            self.tr("No active workout", "Тренировка не начата")
        } else if live.is_some() {
            match w.samples.last().and_then(|s| s[2].as_str()) {
                Some("good") => self.tr("Good signal", "Уверенный сигнал"),
                _ => self.tr("Quality unknown", "Качество неизвестно"),
            }
        } else if w.samples.is_empty() {
            self.tr("Waiting for sensor", "Ожидание датчика")
        } else {
            self.tr("Signal lost", "Сигнал потерян")
        };
        let seconds = if running {
            now.saturating_sub(w.start) / 1000
        } else {
            0
        };
        page = page
            .child(
                row()
                    .h(px(92.))
                    .gap(px(10.))
                    .child(row().size(px(62.)).justify_center().child(icon(
                        "heartfill",
                        49. + 10. * beat,
                        p.pink,
                    )))
                    .child(
                        div()
                            .text_size(px(58.))
                            .line_height(px(76.))
                            .font_weight(FontWeight::SEMIBOLD)
                            .child(current),
                    )
                    .child(p.description(self.tr("BPM", "уд/мин"))),
            )
            .child(p.description(format!(
                "{signal}    {:02}:{:02}:{:02}",
                seconds / 3600,
                seconds / 60 % 60,
                seconds % 60
            )));
        let latest = w
            .samples
            .iter()
            .rev()
            .take_while(|v| v[0].as_u64().unwrap_or(0) + 60000 >= now)
            .filter(|v| v[2] != "poor")
            .map(|v| {
                (
                    60. - now.saturating_sub(v[0].as_u64().unwrap()) as f32 / 1000.,
                    v[1].as_u64().unwrap() as f32,
                )
            })
            .collect::<Vec<_>>();
        let mut chart = p
            .group()
            .gap(px(13.))
            .py(px(16.))
            .child(p.description(self.tr("Last 60 seconds", "Последние 60 секунд")))
            .child(plot(latest.into_iter().rev().collect(), p));
        if let Some((mean, min, max)) = history::stats(&w.samples) {
            chart = chart.child(
                row().justify_between().children(
                    [
                        (self.tr("Average", "Средний"), mean),
                        (self.tr("Minimum", "Минимум"), min),
                        (self.tr("Maximum", "Максимум"), max),
                    ]
                    .map(|(title, n)| col().child(p.description(title)).child(format!("{n}"))),
                ),
            )
        }
        page = page.child(chart);
        let capable = self.device()["capabilities"]["heart_rate"] == true
            && self.device()["aap_connected"] == true;
        if capable && !running && self.device()["heart_rate_enabled"] == true {
            page = page.child(p.description(self.tr(
                "Another window owns this workout.",
                "Тренировка открыта в другом окне.",
            )));
        } else if capable
            && !running
            && self.device()["heart_rate_service"].is_null()
            && !self.opts.simulated()
        {
            page = page.child(p.description(self.tr(
                "No heart rate sensor was reported on this connection.",
                "На этом подключении датчик пульса не обнаружен.",
            )));
        } else if running || capable {
            if !self.pending.values().any(|(m, _)| *m == "set_heart_rate") {
                page = page.child(Self::action(
                    "workout",
                    if running {
                        self.tr("End workout", "Завершить тренировку")
                    } else {
                        self.tr("Start workout", "Начать тренировку")
                    },
                    true,
                    "set_heart_rate",
                    json!({"enabled":!running}),
                    p,
                    cx,
                ))
            } else {
                page =
                    page.child(p.description(self.tr("Waiting for AirPods…", "Ожидание AirPods…")))
            }
        } else {
            page = page.child(p.description(self.tr(
                "Connect AirPods Pro 3 and put them in your ears.",
                "Подключите AirPods Pro 3 и наденьте их.",
            )))
        }
        if let Some(map) = self.saved.as_object().filter(|m| !m.is_empty()) {
            page = page.child(p.heading(self.tr("Workouts", "Тренировки")));
            let mut group = p.group();
            for v in map.values().rev() {
                if v.get("average").is_some() {
                    let secs = v["seconds"].as_u64().unwrap_or(0);
                    let time = history::date(v["start"].as_u64().unwrap_or_default());
                    let summary = v["average"]
                        .as_u64()
                        .map_or("—".into(), |avg| format!("{avg} BPM"));
                    group = group.child(p.item(
                        format!("{time}  ·  {}:{:02}", secs / 60, secs % 60),
                        p.description(summary),
                    ))
                }
            }
            page = page.child(group);
            let mut footer = row().gap(px(10.));
            if !self.opts.simulated() {
                footer = footer.child(
                    button("export", "CSV", p, false)
                        .on_click(cx.listener(|s, _, _, _| s.save(Job::Export))),
                )
            }
            let title = if self.confirm {
                self.tr("Confirm deletion", "Подтвердить удаление")
            } else {
                self.tr("Delete history", "Удалить историю")
            };
            footer = footer.child(button("delete", title, p, false).on_click(cx.listener(
                |s, _, _, cx| {
                    if s.confirm {
                        if s.opts.simulated() {
                            s.saved = json!({})
                        } else {
                            s.save(Job::Delete)
                        }
                    }
                    s.confirm = !s.confirm;
                    cx.notify()
                },
            )));
            page = page.child(footer)
        }
        page.child(p.description(self.tr(
            "For fitness only. Sessions stay on this computer.",
            "Только для фитнеса. Данные остаются на этом компьютере.",
        )))
    }
    #[cfg(feature = "simulator")]
    fn sim_label(&self, key: &'static str) -> &'static str {
        match key {
            "left" => self.tr("Left", "Левый"),
            "right" => self.tr("Right", "Правый"),
            "case" => self.tr("Case", "Кейс"),
            "lid" => self.tr("Lid", "Крышка"),
            "open" => self.tr("Open", "Открыта"),
            "closed" => self.tr("Closed", "Закрыта"),
            "unknown" => self.tr("Unknown", "Неизвестно"),
            "in_ear" => self.tr("In ear", "В ухе"),
            "out_of_ear" => self.tr("Out", "Снят"),
            "in_case" => self.tr("In case", "В кейсе"),
            "link" => self.tr("Connection", "Связь"),
            "connecting" => self.tr("Connecting", "Подключение"),
            "connected" => self.tr("Connected", "Подключены"),
            "reconnecting" => self.tr("Reconnecting", "Переподключение"),
            "limited" => self.tr("Limited", "Ограничено"),
            "disconnected" => self.tr("Disconnected", "Отключены"),
            "lost" => self.tr("Lost", "Потеря"),
            "unavailable" => self.tr("Unavailable", "Недоступны"),
            "other" => self.tr("Other host", "Другой источник"),
            "activity" => self.tr("Activity", "Активность"),
            "playing" => self.tr("Playing", "Музыка"),
            "paused" => self.tr("Paused", "Пауза"),
            "ringing" => self.tr("Ringing", "Вызов"),
            "call" => self.tr("Call", "Разговор"),
            "idle" => self.tr("Idle", "Покой"),
            _ => key,
        }
    }
    #[cfg(feature = "simulator")]
    pub fn simulation(&mut self, p: Palette, cx: &Context<Self>) -> Div {
        let mut page = col().gap(px(10.)).items_center();
        let d = self.device().clone();
        if d.is_null() || self.opts.replay.is_some() {
            return page.child(p.description("SIM · Replay"));
        }
        let mut models = Segments::new("sim-model");
        for model in auricle_desktop::device::catalog() {
            let id = model["id"].as_str().expect("catalogue ID");
            let label = model["name"]
                .as_str()
                .expect("catalogue name")
                .trim_start_matches("AirPods ")
                .replace(" (Wireless Charging Case)", " Qi")
                .replace(" (Lightning)", " Lightning")
                .replace(" (USB-C)", " USB-C");
            models.choice(
                label,
                d["model_id"] == id,
                cx.listener(move |s, _, _, cx| {
                    if s.device()["model_id"] == id {
                        return;
                    }
                    s.end_workout();
                    s.audio = Value::Null;
                    s.notice.clear();
                    simulator::select_model(&mut s.state, id);
                    cx.notify();
                }),
            );
        }
        page = page
            .child(models.render(&mut self.motion, p, cx).w_full())
            .child(p.description(d["model"].as_str().unwrap_or("AirPods").to_owned()))
            .child(self.hero(p, &d, 240.))
            .child(self.battery_row(p, &d, 400.));
        let mut group = p.group();
        for (method, key, values) in [
            ("lid", "lid", vec!["closed", "open", "unknown"]),
            (
                "position",
                "left",
                vec!["in_case", "out_of_ear", "in_ear", "unknown"],
            ),
            (
                "position",
                "right",
                vec!["in_case", "out_of_ear", "in_ear", "unknown"],
            ),
            (
                "link",
                "link",
                vec![
                    "connecting",
                    "connected",
                    "reconnecting",
                    "limited",
                    "disconnected",
                    "lost",
                    "unavailable",
                    "other",
                ],
            ),
            (
                "activity",
                "activity",
                vec!["playing", "paused", "ringing", "call", "idle"],
            ),
        ] {
            if headset(&d) && matches!(method, "lid" | "position") {
                continue;
            }
            let current = if method == "position" {
                &d["ear"][key]
            } else {
                &d[key]
            };
            let mut line = Segments::new(key);
            for k in values {
                line.action(
                    self.sim_label(k),
                    current == k,
                    method,
                    json!({"key":key,"value":k}),
                    cx,
                );
            }
            group = group
                .child(p.description(self.sim_label(key)))
                .child(line.render(&mut self.motion, p, cx).my(px(3.)))
        }
        for &k in parts(&d) {
            let b = &d["battery"][k];
            let mut line = row()
                .flex_wrap()
                .gap(px(8.))
                .py(px(6.))
                .child(if headset(&d) {
                    self.tr("Headphones", "Наушники")
                } else {
                    self.sim_label(k)
                })
                .child(self.stepper(k, b["level"].as_i64().unwrap_or(-1), (0, 100, 5), p, cx));
            for (field, label) in [
                ("charging", self.tr("Charge", "Зарядка")),
                ("present", self.tr("Live", "Свежие")),
            ] {
                let on = b[field] == true;
                line = line.child(
                    row().gap(px(5.)).child(p.description(label)).child(
                        switch_control(&mut self.motion, &format!("{k}-{field}"), on, true, p, cx)
                            .on_click(cx.listener(move |s, _, _, cx| {
                                s.invoke("charge", json!({"key":k,"field":field,"value":!on}), cx)
                            })),
                    ),
                );
            }
            group = group.child(line.child(Self::action(
                format!("{k}-unknown"),
                "?",
                b["level"] == -1,
                "charge",
                json!({"key":k,"field":"level","value":-1}),
                p,
                cx,
            )));
        }
        page.child(group).child(
            button(
                "bad-frame",
                self.tr("Protocol error", "Ошибка протокола"),
                p,
                false,
            )
            .on_click(cx.listener(|s, _, _, cx| {
                s.event(
                    Event::Frame(
                        json!({"event":"error","data":{"message":"SIM · invalid AAP frame"}}),
                    ),
                    cx,
                )
            })),
        )
    }
}
