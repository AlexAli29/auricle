use serde_json::{Value, json};

pub const PARTS: [&str; 3] = ["left", "right", "case"];
pub const NOISE: [&str; 4] = ["off", "transparency", "adaptive", "anc"];

pub fn supports_noise_mode(d: &Value, mode: &str) -> bool {
    d["capabilities"]["noise_control"] == true
        && match mode {
            // A provisional Off report during negotiation is not permission.
            "off" => d["aap_connected"] == true && d["settings"]["allow_off"] == "on",
            "adaptive" => d["capabilities"]["adaptive_mode"] == true,
            "transparency" | "anc" => true,
            _ => false,
        }
}

/// Keep each mode's wire bit when earlier controls are hidden.
pub fn listening_modes(d: &Value) -> impl Iterator<Item = (&'static str, u64)> + '_ {
    NOISE
        .into_iter()
        .zip([1, 4, 8, 2])
        .filter(move |(mode, _)| supports_noise_mode(d, mode))
}

pub fn catalog() -> &'static [Value] {
    static CATALOG: std::sync::OnceLock<Vec<Value>> = std::sync::OnceLock::new();
    CATALOG.get_or_init(|| {
        serde_json::from_str(include_str!("../../internal/airpods/models.json"))
            .expect("invalid embedded AirPods catalogue")
    })
}

pub fn model(id: &str) -> Option<&'static Value> {
    catalog().iter().find(|m| m["id"] == id)
}

/// Prefer stable identifiers over display names. Older snapshots have only
/// model_kind, a product name and sometimes a hardware number.
pub fn identity(d: &Value) -> Option<&'static Value> {
    d["model_id"]
        .as_str()
        .and_then(model)
        .or_else(|| {
            d["model_number"].as_str().and_then(|number| {
                catalog().iter().find(|m| {
                    m["numbers"]
                        .as_array()
                        .is_some_and(|a| a.iter().any(|n| n == number))
                })
            })
        })
        .or_else(|| catalog().iter().find(|m| m["name"] == d["model"]))
}

pub fn artwork(d: &Value) -> &'static str {
    if let Some(art) = identity(d).and_then(|m| m["art"].as_str()) {
        return art;
    }
    let name = d["model"].as_str().unwrap_or_default();
    if d["model_kind"] == "airpods_max" || name.starts_with("AirPods Max") {
        "max"
    } else if d["model_kind"] == "airpods_pro" || name.starts_with("AirPods Pro") {
        "pro"
    } else if name.contains("3rd generation") {
        "open3"
    } else if name.contains("1st generation") || name.contains("2nd generation") {
        "classic"
    } else if d["model_kind"] == "airpods" || name.starts_with("AirPods") {
        "open"
    } else {
        "pro3"
    }
}

pub fn headset(d: &Value) -> bool {
    artwork(d) == "max"
}

pub fn parts(d: &Value) -> &'static [&'static str] {
    if headset(d) { &PARTS[..1] } else { &PARTS }
}

#[derive(Clone, Copy, PartialEq, Debug)]
pub enum Position {
    Unknown,
    Case,
    Out,
    Worn,
}
impl Position {
    fn parse(s: &Value) -> Self {
        match s.as_str() {
            Some("in_case") => Self::Case,
            Some("out_of_ear") => Self::Out,
            Some("in_ear") => Self::Worn,
            _ => Self::Unknown,
        }
    }
}

#[derive(Default, Copy, Clone, Debug)]
pub struct Battery {
    pub level: Option<u8>,
    pub live: bool,
    pub charging: bool,
}

pub fn batteries(d: &Value, online: bool) -> [Battery; 3] {
    PARTS.map(|k| {
        let b = &d["battery"][k];
        let level = b["level"].as_u64().filter(|x| *x <= 100).map(|x| x as u8);
        let live = online && b["present"] == true && level.is_some();
        Battery {
            level,
            live,
            charging: live && b["charging"] == true,
        }
    })
}

pub fn placement(d: &Value) -> [Position; 2] {
    if d["aap_connected"] != true {
        return [Position::Unknown; 2];
    }
    let ear = &d["ear"];
    let p = Position::parse(&ear["primary"]);
    let s = Position::parse(&ear["secondary"]);
    let side = [
        Position::parse(&ear["left"]),
        Position::parse(&ear["right"]),
    ];
    if ear.get("left").is_some() || ear.get("right").is_some() {
        return side;
    }
    // Legacy daemons: symmetric reports are unambiguous. Never index by role.
    if p == s {
        return [p, s];
    }
    match (d["stowed_side"].as_str(), d["worn_side"].as_str(), p, s) {
        (Some("left"), Some("right"), Position::Case, other)
        | (Some("left"), Some("right"), other, Position::Case) => [Position::Case, other],
        (Some("right"), Some("left"), Position::Case, other)
        | (Some("right"), Some("left"), other, Position::Case) => [other, Position::Case],
        _ => [Position::Unknown; 2],
    }
}

pub fn selected<'a>(state: &'a Value, address: &str) -> Option<&'a Value> {
    let devices = state["devices"].as_array()?;
    let mut paired = devices
        .iter()
        .filter(|d| d["paired"] == true && d["address"].as_str().is_some_and(|a| !a.is_empty()));
    paired.find(|d| {
        address.is_empty()
            || d["address"]
                .as_str()
                .is_some_and(|id| id.eq_ignore_ascii_case(address))
    })
}

pub fn waybar(state: &Value) -> Value {
    let Some(d) = selected(state, "").filter(|d| d["connected"] == true) else {
        return json!({"text":"","class":"disconnected"});
    };
    let b = batteries(d, true);
    let labels = if headset(d) {
        &["Max"][..]
    } else {
        &["L", "R", "C"][..]
    };
    let text = b
        .iter()
        .zip(labels)
        .filter_map(|(b, k)| b.level.filter(|_| b.live).map(|n| format!("{k} {n}%")))
        .collect::<Vec<_>>()
        .join("  ");
    json!({"text":if text.is_empty(){"AirPods".to_owned()}else{text},"class":"connected","tooltip":d["model"]})
}

#[cfg(test)]
mod tests {
    use super::*;
    use proptest::prelude::*;

    #[test]
    fn only_explicit_off_permission_adds_the_fourth_mode() {
        let mut d = json!({"aap_connected":true, "noise_mode":"off",
            "capabilities":{"noise_control":true,"adaptive_mode":true}});
        let standard = [("transparency", 4), ("adaptive", 8), ("anc", 2)];
        assert_eq!(listening_modes(&d).collect::<Vec<_>>(), standard);
        for flag in [Value::Null, json!("unknown"), json!("off"), json!(true)] {
            d["settings"] = json!({"allow_off":flag});
            assert_eq!(listening_modes(&d).collect::<Vec<_>>(), standard);
        }
        d["settings"]["allow_off"] = json!("on");
        assert_eq!(listening_modes(&d).next(), Some(("off", 1)));
        assert_eq!(listening_modes(&d).count(), 4);
        d["aap_connected"] = json!(false);
        assert_eq!(listening_modes(&d).collect::<Vec<_>>(), standard);
        d["capabilities"]["adaptive_mode"] = json!(false);
        assert_eq!(listening_modes(&d).count(), 2);
    }

    proptest! {
        #[test]
        fn charge_invariants(n in -128i64..300,present in any::<bool>(),online in any::<bool>()) {
            let d=json!({"battery":{"left":{"level":n,"present":present,"charging":true}}});
            let b=batteries(&d,online);
            prop_assert_eq!(b[0].level.is_some(),(0..=100).contains(&n));
            prop_assert_eq!(b[0].charging,(0..=100).contains(&n)&&present&&online);
            prop_assert_eq!(b[1].level,None);
        }
    }
    #[test]
    fn legacy_profiles_and_custom_aliases() {
        assert_eq!(
            artwork(&json!({"model":"AirPods (2nd generation)"})),
            "classic"
        );
        assert_eq!(
            artwork(&json!({"model":"AirPods (3rd generation)"})),
            "open3"
        );
        assert_eq!(
            artwork(&json!({"model":"AirPods Pro (2nd generation)"})),
            "pro"
        );
        assert_eq!(
            artwork(&json!({"name":"Max","model_kind":"airpods","model_number":"A3055"})),
            "open"
        );
        assert_eq!(
            artwork(&json!({"name":"AirPods Pro","model_kind":"airpods_max"})),
            "max"
        );
    }

    #[test]
    fn roles_are_not_sides() {
        let mut d = json!({"aap_connected":true,"ear":{"primary":"in_ear","secondary":"in_case"}});
        assert_eq!(placement(&d), [Position::Unknown; 2]);
        d["stowed_side"] = json!("left");
        d["worn_side"] = json!("right");
        assert_eq!(placement(&d), [Position::Case, Position::Worn]);
        d["ear"]["left"] = json!("unknown");
        assert_eq!(placement(&d), [Position::Unknown; 2]);
    }
    #[test]
    fn empty_or_foreign_is_not_selected() {
        let state = json!({"devices":[{"paired":true,"address":"AA"}]});
        assert!(selected(&state, "BB").is_none());
        assert!(selected(&state, "aa").is_some());
        for devices in [
            json!([]),
            Value::Null,
            json!([{"paired":false,"address":"other"}]),
        ] {
            assert!(selected(&json!({"devices":devices}), "").is_none());
        }
    }
}
