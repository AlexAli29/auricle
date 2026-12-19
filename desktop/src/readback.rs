//! Device controls commit only when both the IPC reply and device state agree.
use serde_json::Value;

#[derive(Debug)]
pub struct Change {
    pub id: u64,
    pub method: &'static str,
    pub params: Value,
    pub accepted: bool,
}

#[derive(Debug, PartialEq)]
pub enum Outcome {
    Waiting,
    Applied,
    Interrupted,
}

impl Change {
    pub fn new(id: u64, method: &'static str, params: &Value) -> Option<Self> {
        matches!(
            method,
            "set_noise_mode" | "set_device_setting" | "set_device_level"
        )
        .then(|| Self {
            id,
            method,
            params: params.clone(),
            accepted: false,
        })
    }

    pub fn matches(&self, device: &Value) -> bool {
        let p = &self.params;
        if device["address"] != p["address"] || device["aap_connected"] != true {
            return false;
        }
        let key = p["key"].as_str().unwrap_or_default();
        match self.method {
            "set_noise_mode" => p["mode"].is_string() && device["noise_mode"] == p["mode"],
            "set_device_setting" => {
                device["settings"][key] == if p["enabled"] == true { "on" } else { "off" }
            }
            "set_device_level" => p["value"].is_number() && device["levels"][key] == p["value"],
            _ => false,
        }
    }

    pub fn outcome(&self, device: &Value) -> Outcome {
        if device["address"] != self.params["address"]
            || device["aap_connected"] != true
            || device["connected"] != true
        {
            Outcome::Interrupted
        } else if self.accepted && self.matches(device) {
            Outcome::Applied
        } else {
            Outcome::Waiting
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn acknowledgement_and_report_can_arrive_in_either_order() {
        let mut d =
            json!({"address":"target","connected":true,"aap_connected":true,"noise_mode":"anc"});
        let mut change = Change::new(
            4,
            "set_noise_mode",
            &json!({"mode":"adaptive","address":"target"}),
        )
        .unwrap();
        change.accepted = true;
        assert_eq!(change.outcome(&d), Outcome::Waiting);
        d["noise_mode"] = json!("adaptive");
        assert_eq!(change.outcome(&d), Outcome::Applied);
        change.accepted = false;
        assert_eq!(change.outcome(&d), Outcome::Waiting);
        d["noise_mode"] = json!("off");
        change.accepted = true;
        assert_eq!(change.outcome(&d), Outcome::Waiting);
        d["address"] = json!("another");
        assert_eq!(change.outcome(&d), Outcome::Interrupted);
    }

    #[test]
    fn missing_zero_or_false_and_disconnected_devices_do_not_confirm() {
        let mut d = json!({"address":"target","connected":true,"aap_connected":true});
        for (m, p, group, expected) in [
            (
                "set_device_level",
                json!({"address":"target","key":"adaptive_strength","value":0}),
                "levels",
                json!(0),
            ),
            (
                "set_device_setting",
                json!({"address":"target","key":"volume_swipe","enabled":false}),
                "settings",
                json!("off"),
            ),
        ] {
            let mut c = Change::new(10, m, &p).unwrap();
            c.accepted = true;
            d["aap_connected"] = json!(true);
            assert_eq!(c.outcome(&d), Outcome::Waiting);
            d[group][p["key"].as_str().unwrap()] = expected;
            assert_eq!(c.outcome(&d), Outcome::Applied);
            d["aap_connected"] = json!(false);
            assert_eq!(c.outcome(&d), Outcome::Interrupted);
        }
        assert!(Change::new(2, "get_state", &json!({})).is_none());
    }
}
