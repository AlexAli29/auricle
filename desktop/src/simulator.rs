//! Development-only fixtures. No device, filesystem writes or audio commands.
use crate::device::{headset, model, parts};
use crate::ipc::{self, Event};
use anyhow::Result;
use serde_json::{Value, json};
use std::{fs::File, io::BufReader, thread, time::Duration};

pub fn replay(path: std::path::PathBuf) -> async_channel::Receiver<Event> {
    let (tx, rx) = async_channel::bounded(32);
    thread::spawn(move || {
        let run = || -> Result<()> {
            let mut r = BufReader::new(File::open(path)?);
            let mut last = 0;
            use std::io::BufRead;
            while !r.fill_buf()?.is_empty() {
                let line = ipc::frame(&mut r)?;
                let now = line["time"].as_u64().unwrap_or(last + 300);
                if last != 0 {
                    thread::sleep(Duration::from_millis(now.saturating_sub(last).min(60000)))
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
    rx
}

pub fn pulse(address: &str, timestamp: u64, tick: usize) -> Value {
    const SERIES: [u32; 14] = [82, 86, 93, 96, 92, 98, 105, 101, 104, 97, 95, 94, 88, 84];
    json!({"address":address,"timestamp_ms":timestamp,"bpm":SERIES[tick%SERIES.len()],"quality":"good"})
}

pub fn initial() -> (Value, Value) {
    let mut state = json!({"devices":[],"daemon_version":"SIM","spatial":{"mode":"fixed","available":true,"enabled":true,"active":true,"intensity":80,"eq":[0,0,0],"layout":"stereo","hrtf":"default","profiles":["default"]}});
    select_model(&mut state, "pro-3");
    (
        state,
        json!({"auto_connect":false,"auto_pause":true,"auto_resume":true,"pause_on_single_ear":true,"notify_connect":true,"notify_low_battery":true,"low_battery_threshold":20,"tray_enabled":true,"fast_updates":false}),
    )
}

pub fn select_model(state: &mut Value, id: &str) {
    let Some(m) = model(id) else { return };
    let caps = &m["capabilities"];
    let mut d = json!({
        "name":m["name"],"address":"SIM","model":m["name"],"model_kind":m["kind"],
        "model_id":id,"model_number":m["numbers"][0],
        "paired":true,"connected":true,"link":"connected","activity":"idle","codec":"a2dp-sink-aac","balance":0,"aap_connected":true,"audio_profile":"a2dp",
        "capabilities":caps, "settings":{"ear_detection":"on"}, "levels":{"tone_volume":70}
    });
    if !headset(&d) {
        d["lid"] = json!("open");
        d["ear"] = json!({"left":"in_ear","right":"in_ear"});
        d["levels"]["microphone"] = json!(0);
        if m["art"] != "classic" {
            d["levels"]["press_speed"] = json!(0);
            d["levels"]["hold_duration"] = json!(0);
        }
    }
    if caps["noise_control"] == true {
        d["noise_mode"] = json!("anc");
        d["settings"]["allow_off"] = json!("on");
        if !headset(&d) {
            d["settings"]["one_bud_anc"] = json!("off");
        }
    }
    if caps["adaptive_mode"] == true {
        d["levels"]["adaptive_strength"] = json!(50);
        d["settings"]["adaptive_volume"] = json!("off");
    }
    if caps["conversation_awareness"] == true {
        d["settings"]["conversation_awareness"] = json!("on");
    }
    if matches!(id, "pro-2" | "pro-2-usbc" | "pro-3" | "airpods-5-wireless") {
        d["settings"]["volume_swipe"] = json!("on");
        d["levels"]["swipe_interval"] = json!(1);
    }
    for (&part, level) in parts(&d).iter().zip([88, 92, 64]) {
        d["battery"][part] = json!({"level":level,"charging":part=="case","present":true});
    }
    if caps["head_tracking"] != true && state["spatial"]["mode"] == "tracked" {
        state["spatial"]["mode"] = json!("fixed");
    }
    state["devices"] = json!([d]);
}

pub fn waiting(state: &mut Value) {
    let d = &mut state["devices"][0];
    d["connecting"] = json!(true);
    d["connected"] = json!(false);
    d["aap_connected"] = json!(false);
    d["link"] = json!("connecting");
    d["battery"] = Value::Null;
}

pub fn change(state: &mut Value, settings: &mut Value, method: &str, p: &Value) -> Value {
    let d = &mut state["devices"][0];
    let k = p["key"].as_str().unwrap_or_default();
    match method {
        "set_settings" => {
            if let Some(patch) = p.as_object() {
                for (k, v) in patch {
                    settings[k] = v.clone()
                }
            }
        }
        "set_noise_mode"
            if d["capabilities"]["noise_control"] != true
                || (p["mode"] == "adaptive" && d["capabilities"]["adaptive_mode"] != true)
                || (p["mode"] == "off" && d["settings"]["allow_off"] == "off") =>
        {
            return Value::Null;
        }
        "set_noise_mode" => d["noise_mode"] = p["mode"].clone(),
        "get_audio_controls" | "set_audio_codec" | "set_balance" => {
            if let Some(codec) = p.get("codec") {
                d["codec"] = codec.clone()
            }
            if let Some(balance) = p.get("balance") {
                d["balance"] = balance.clone()
            }
            return json!({"codecs":["a2dp-sink-aac","a2dp-sink-sbc"],"codec":d["codec"],"balance":d["balance"]});
        }
        "set_audio_profile" => d["audio_profile"] = p["profile"].clone(),
        "set_device_setting" => {
            d["settings"][k] = json!(if p["enabled"] == true { "on" } else { "off" })
        }
        "set_device_level" => d["levels"][k] = p["value"].clone(),
        "set_heart_rate" if d["capabilities"]["heart_rate"] != true => return Value::Null,
        "set_heart_rate" => {
            d["heart_rate_enabled"] = p["enabled"].clone();
            return json!({"enabled":p["enabled"]});
        }
        "rename_device" => d["name"] = p["name"].clone(),
        "set_spatial_audio"
            if p["mode"] == "tracked" && d["capabilities"]["head_tracking"] != true =>
        {
            return Value::Null;
        }
        "set_spatial_audio" => {
            let s = &mut state["spatial"];
            for k in ["mode", "enabled", "layout", "hrtf", "intensity", "eq"] {
                if !p[k].is_null() {
                    s[k] = p[k].clone()
                }
            }
            s["active"] = s["enabled"].clone();
        }
        "connect_device" | "disconnect_device" | "link" => {
            let connected =
                method == "connect_device" || p["value"] == "limited" || p["value"] == "connected";
            d["connected"] = json!(connected);
            if !connected {
                d["activity"] = json!("idle");
                d["heart_rate_enabled"] = json!(false)
            }
            d["connecting"] = json!(p["value"] == "connecting");
            d["aap_connected"] = json!(connected && p["value"] != "limited");
            d["link"] = p["value"].clone();
            for &part in parts(d) {
                d["battery"][part]["present"] = json!(connected)
            }
        }
        "position" => d["ear"][k] = p["value"].clone(),
        "lid" | "activity" => d[method] = p["value"].clone(),
        "charge" => d["battery"][k][p["field"].as_str().unwrap()] = p["value"].clone(),
        "get_diagnostics" => {
            return json!({"checks":[{"title":"JSON Lines","status":"ok","detail":"SIM · local fixtures"},{"title":"BlueZ · AAP","status":"warn","detail":"SIM · offline"}]});
        }
        _ => return Value::Null,
    }
    json!({})
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn all_variants_reset_to_supported_controls() {
        use crate::device::{artwork, catalog, waybar};
        let (mut state, mut settings) = initial();
        let mut ids = std::collections::HashSet::new();
        for entry in catalog() {
            let id = entry["id"].as_str().unwrap();
            assert!(ids.insert(id));
            select_model(&mut state, id);
            let d = &state["devices"][0];
            assert_eq!(d["model_id"], id);
            assert_eq!(artwork(d), entry["art"]);
            assert_eq!(
                d["noise_mode"].is_string(),
                d["capabilities"]["noise_control"] == true
            );
            assert_eq!(
                d["settings"]["conversation_awareness"].is_string(),
                d["capabilities"]["conversation_awareness"] == true
            );
            assert_eq!(
                d["levels"]["swipe_interval"].is_number(),
                matches!(id, "pro-2" | "pro-2-usbc" | "pro-3" | "airpods-5-wireless")
            );
            if headset(d) {
                assert_eq!(waybar(&state)["text"], "Max 88%");
                assert!(
                    d["lid"].is_null()
                        && d["battery"]["right"].is_null()
                        && d["battery"]["case"].is_null()
                );
            }
            assert_eq!(
                !change(
                    &mut state,
                    &mut settings,
                    "set_heart_rate",
                    &json!({"enabled":true})
                )
                .is_null(),
                id == "pro-3"
            );
        }
        assert_eq!(ids.len(), 14);
        state["spatial"]["mode"] = json!("tracked");
        select_model(&mut state, "airpods-1");
        assert_eq!(state["spatial"]["mode"], "fixed");
        assert!(
            change(
                &mut state,
                &mut settings,
                "set_noise_mode",
                &json!({"mode":"anc"})
            )
            .is_null()
        );
    }

    #[test]
    fn matrix() {
        let (mut state, mut prefs) = initial();
        let positions = ["unknown", "in_case", "in_ear", "out_of_ear"];
        for lid in ["unknown", "open", "closed"] {
            for left in positions {
                for right in positions {
                    change(&mut state, &mut prefs, "lid", &json!({"value":lid}));
                    for (side, v) in [("left", left), ("right", right)] {
                        change(
                            &mut state,
                            &mut prefs,
                            "position",
                            &json!({"key":side,"value":v}),
                        );
                    }
                    let d = &state["devices"][0];
                    assert_eq!(d["lid"], lid);
                    assert_eq!(d["ear"]["left"], left);
                    assert_eq!(d["ear"]["right"], right);
                }
            }
        }
    }
}
