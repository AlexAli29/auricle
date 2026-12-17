use serde_json::{Value, json};

pub const PARTS: [&str; 3] = ["left", "right", "case"];
pub const NOISE: [&str; 4] = ["off", "transparency", "adaptive", "anc"];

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
    let text = b
        .iter()
        .zip(["L", "R", "C"])
        .filter_map(|(b, k)| b.level.filter(|_| b.live).map(|n| format!("{k} {n}%")))
        .collect::<Vec<_>>()
        .join("  ");
    json!({"text":if text.is_empty(){"AirPods".to_owned()}else{text},"class":"connected","tooltip":d["model"]})
}

#[cfg(test)]
mod tests {
    use super::*;
    use proptest::prelude::*;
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
