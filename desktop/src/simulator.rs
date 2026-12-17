//! Entirely local fixtures. No device, filesystem writes or audio commands.
use crate::device::PARTS;
use serde_json::{Value, json};

pub fn initial() -> (Value, Value) {
    let mut d = json!({
        "name":"AirPods Pro 3","address":"SIM","model":"AirPods Pro 3","model_kind":"airpods_pro",
        "paired":true,"connected":true,"link":"connected","activity":"idle","codec":"a2dp-sink-aac","balance":0,"aap_connected":true,"noise_mode":"anc","audio_profile":"a2dp",
        "capabilities":{"noise_control":true,"adaptive_mode":true,"heart_rate":true,"head_tracking":true},
        "lid":"open","ear":{"left":"in_ear","right":"in_ear"},
        "settings":{"ear_detection":"on","one_bud_anc":"off","conversation_awareness":"on","adaptive_volume":"off","volume_swipe":"on","allow_off":"on"},
        "levels":{"tone_volume":70,"adaptive_strength":50,"microphone":0,"press_speed":0,"hold_duration":0,"swipe_interval":1}
    });
    for (part, level) in PARTS.into_iter().zip([88, 92, 64]) {
        d["battery"][part] = json!({"level":level,"charging":part=="case","present":true});
    }
    (
        json!({"devices":[d],"daemon_version":"SIM","spatial":{"mode":"fixed","available":true,"enabled":true,"active":true,"intensity":80,"eq":[0,0,0],"layout":"stereo","hrtf":"default","profiles":["default"]}}),
        json!({"auto_connect":false,"auto_pause":true,"auto_resume":true,"pause_on_single_ear":true,"notify_connect":true,"notify_low_battery":true,"low_battery_threshold":20,"tray_enabled":true,"fast_updates":false}),
    )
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
        "set_heart_rate" => {
            d["heart_rate_enabled"] = p["enabled"].clone();
            return json!({"enabled":p["enabled"]});
        }
        "rename_device" => d["name"] = p["name"].clone(),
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
            for part in PARTS {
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
