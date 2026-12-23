pragma ComponentBehavior: Bound
import QtQuick
import QtQuick.Controls as QQ
import Quickshell
import Quickshell.Io
import qs.Ui
import qs.Commons
import qs.Commons as Commons
import "Model.js" as Model

Item {
  id: root
  readonly property var fonts: Style.font
  required property var host
  required property var strings
  readonly property var api: host.service
  readonly property var device: host.device
  readonly property bool online: api?.available ?? false
  readonly property bool connected: online && !!device?.connected
  readonly property bool control: connected && !!device.aap_connected
  readonly property var pending: api?.pending
  readonly property var modes: Model.modes(device)
  readonly property var spatial: api?.spatial
  readonly property bool spatialHere: !!spatial?.available && (!spatial.enabled && !spatial.active ||
    Model.address(spatial.address) === device?.address)
  readonly property string guide: spatial?.mode === "tracked" && spatial.active ? (spatial.calibration || "") : ""
  readonly property string status: !online ? api?.status || "offline" : !device ? "empty"
    : device.connecting ? "connecting" : !connected ? "disconnected" : !control ? "limited" : "connected"
  property bool expanded: false
  implicitHeight: body.implicitHeight
  function t(key) { return strings.t(key) }
  function submit(method, params) { if (api) api.command(method, params) }
  function toggleLink() { submit(connected ? "disconnect_device" : "connect_device", {}) }
  function modePending(method) { return pending?.method === method ? pending.params.mode : "" }

  Connections {
    target: root.host
    function onOpenedChanged() {
      if (!root.host.opened) {
        root.api?.stopMeasure()
        root.expanded = false
        scroll.contentY = 0
      }
    }
  }
  Keys.onEscapePressed: host.close()
  Keys.onPressed: event => {
    if (event.key === Qt.Key_Tab || event.key === Qt.Key_Backtab) {
      if (host.switchPanel(event.key === Qt.Key_Tab ? 1 : -1)) event.accepted = true
      return
    }
    if (![Qt.Key_Down,Qt.Key_Up,Qt.Key_Left,Qt.Key_Right].includes(event.key)) return
    const forward = event.key === Qt.Key_Down || event.key === Qt.Key_Right
    const item = (root.Window.activeFocusItem || root).nextItemInFocusChain(forward)
    if (!item) return
    item.forceActiveFocus(Qt.TabFocusReason)
    const y = item.mapToItem(body,0,0).y
    scroll.contentY = Math.max(0, Math.min(y,Math.max(scroll.contentY, y + item.height - scroll.height)))
    event.accepted = true
  }

  component Action: Button {
    focusable: true
    width: parent.width
    height: Style.space(31)
    Accessible.name: text
    Accessible.role: Accessible.Button
    Accessible.onPressAction: clicked()
  }
  component Copy: Text {
    width: parent.width
    textFormat: Text.PlainText
    color: Commons.Color.foreground
    font.family: Style.fontFamily
    font.pixelSize: root.fonts.body
    wrapMode: Text.Wrap
  }
  component Setting: CursorSurface {
    id: row
    required property string key
    readonly property string stateValue: root.device?.settings?.[key] || ""
    readonly property bool on: stateValue === "on"
    readonly property bool waiting: root.pending?.params.key === key
    visible: root.control && ["on","off"].includes(stateValue) &&
      (key !== "one_bud_anc" || root.device.model_kind !== "airpods_max")
    width: parent.width
    height: Style.space(32)
    hasCursor: activeFocus || hit.containsMouse
    activeFocusOnTab: true
    Accessible.name: root.t(key)
    Accessible.role: Accessible.CheckBox
    Accessible.checked: on
    Accessible.onPressAction: flip()
    Keys.onSpacePressed: flip()
    Keys.onReturnPressed: flip()
    function flip() { root.submit("set_device_setting", {key:key, enabled:!on}) }
    Copy {
      anchors.verticalCenter: parent.verticalCenter
      width: Math.max(0,parent.width - knob.width - Style.space(8))
      text: (row.waiting ? "… " : "") + root.t(row.key)
      elide: Text.ElideRight
      maximumLineCount: 1
    }
    ToggleSwitch {
      id: knob
      anchors.right: parent.right
      anchors.verticalCenter: parent.verticalCenter
      interactive: false
      checked: row.on
      busy: row.waiting
      trackHeight: Style.space(18)
    }
    MouseArea {
      id: hit
      anchors.fill: parent
      hoverEnabled: true
      cursorShape: Qt.PointingHandCursor
      onClicked: row.flip()
    }
  }

  Flickable {
    id: scroll
    anchors.fill: parent
    contentHeight: body.implicitHeight
    contentWidth: width
    interactive: contentHeight > height
    clip: true
    boundsBehavior: Flickable.StopAtBounds
    QQ.ScrollBar.vertical: QQ.ScrollBar { policy: scroll.interactive ? QQ.ScrollBar.AsNeeded : QQ.ScrollBar.AlwaysOff }
    Column {
      id: body
      width: scroll.width
      spacing: Style.space(10)
      PanelHero {
        title: root.device?.name || "Auricle"
        meta: root.pending ? root.t("waiting") :
          root.t(root.status) + (root.connected && Model.wear(root.device) ? " · " + root.t(Model.wear(root.device)) : "")
        iconComponent: PodsIcon { ink: Commons.Color.foreground; width: root.fonts.display; height: width }
        trailingControl: PanelActionButton {
          iconText: "󰏌"
          focusable: true
          tooltipText: root.t("open")
          Accessible.role: Accessible.Button
          Accessible.name: tooltipText
          Accessible.onPressAction: clicked()
          onClicked: root.api?.openApp()
        }
      }
      PanelSeparator {}
      Column {
        visible: root.online && (root.api?.devices.length ?? 0) > 1
        width: parent.width
        Repeater {
          model: root.api?.devices.length > 1 ? root.api.devices : []
          Action {
            required property var modelData
            text: modelData.name
            selected: modelData.address === root.device?.address
            iconText: selected ? "" : ""
            onClicked: root.api.select(modelData.address)
          }
        }
      }
      Copy {
        visible: !feedback.visible && (!!root.api?.issue || !!root.api?.missingApp)
        color: Commons.Color.urgent
        text: root.t(root.api?.missingApp ? "missingApp" : root.api?.issue || "")
      }
      Action {
        visible: !root.connected || !!root.api?.missingApp || root.api?.issue === "install"
        readonly property string action: root.api?.missingApp || root.api?.issue === "install" || root.status === "incompatible" ? "install"
          : root.status === "offline" ? "start" : !root.online || !root.device ? "bluetooth"
          : root.pending || root.device.connecting ? "connecting" : "connect"
        text: root.t(action)
        bordered: true
        onClicked: {
          if (action === "start") root.api?.start()
          if (action === "install") root.api?.install()
          if (action === "connect") root.toggleLink()
          if (action === "bluetooth") {
            root.host.close()
            Quickshell.execDetached(["omarchy-shell","omarchy.bluetooth","open"])
          }
        }
      }
      Batteries {
        width: parent.width
        visible: !!root.device && root.online
        device: root.device
        strings: root.strings
        threshold: root.api?.threshold ?? 20
      }
      Copy {
        visible: !!root.device && Model.parts(root.device).some(k => {
          const b = Model.battery(root.device,k)
          return b.level >= 0 && !b.live
        })
        text: root.t("stale")
        font.pixelSize: root.fonts.bodySmall
        horizontalAlignment: Text.AlignHCenter
      }
      Playback {
        width: parent.width
        host: root.host
        strings: root.strings
      }
      PanelSeparator { visible: root.connected }
      PanelSectionHeader { visible: root.control && root.modes.length > 0; text: root.t("modes").toUpperCase() }
      Choices {
        width: parent.width
        options: root.control ? root.modes : []
        slots: 2
        strings: root.strings
        current: root.device?.noise_mode || ""
        waiting: root.modePending("set_noise_mode")
        busy: !!root.pending
        onPicked: choice => root.submit("set_noise_mode", {mode:choice})
      }
      Column {
        id: strength
        width: parent.width
        visible: root.control && root.device.noise_mode === "adaptive" && Number.isInteger(root.device.levels?.adaptive_strength)
        readonly property bool stepped: Model.steppedStrength(root.device)
        PanelSectionHeader { text: root.t("strength") }
        Choices {
          width: parent.width
          options: strength.stepped ? ["strength0","strength50","strength100"] : []
          strings: root.strings
          current: "strength" + root.device?.levels?.adaptive_strength
          waiting: root.pending?.params.key === "adaptive_strength" ? "strength" + root.pending.params.value : ""
          busy: !!root.pending
          onPicked: choice => root.submit("set_device_level", {key:"adaptive_strength",value:Number(choice.slice(8))})
        }
        PanelSlider {
          visible: !strength.stepped
          enabled: !root.pending
          width: parent.width
          bar: root.host.bar
          integer: true
          maximum: 100
          step: 5
          activeFocusOnTab: true
          Accessible.name: root.t("strength")
          Accessible.role: Accessible.Slider
          knobColor: activeFocus ? Commons.Color.accent : Commons.Color.foreground
          value: root.device?.levels?.adaptive_strength ?? 0
          property string targetAddress: ""
          onDraggingChanged: if (dragging) targetAddress = root.device?.address || ""
          onReleased: v => {
            if ((!targetAddress || targetAddress === root.device?.address) && v !== value)
              root.submit("set_device_level",{key:"adaptive_strength",value:v})
            targetAddress = ""
          }
          Keys.onLeftPressed: released(Math.max(0,value-step))
          Keys.onRightPressed: released(Math.min(100,value+step))
        }
      }
      Setting { key: "conversation_awareness" }
      PanelSectionHeader { visible: spatialModes.visible; text: root.t("spatial").toUpperCase() }
      Choices {
        id: spatialModes
        width: parent.width
        options: !root.connected || !root.spatialHere ? [] :
          root.control && root.device.capabilities?.head_tracking ? ["off","fixed","tracked"] : ["off","fixed"]
        strings: root.strings
        current: root.spatial?.mode || "off"
        waiting: root.modePending("set_spatial_audio")
        busy: !!root.pending
        onPicked: choice => root.submit("set_spatial_audio", {mode:choice, auto_route:choice !== "off"})
      }
      Copy {
        visible: spatialModes.visible && !!root.spatial?.active
        font.pixelSize: root.fonts.bodySmall
        text: root.t(root.spatial?.default_output ? "routed" : "route")
      }
      Copy {
        visible: spatialModes.visible && root.spatial?.mode === "tracked" && !!root.spatial?.active
        font.pixelSize: root.fonts.bodySmall
        text: root.t(Model.motionHint(root.spatial))
      }
      Action {
        visible: spatialModes.visible && root.control && ["ready","waiting","calibrated"].includes(root.guide)
        enabled: !root.pending
        text: root.t(root.guide === "waiting" ? "retryMotion" : root.guide === "ready" ? "calibrate" : "recenter")
        onClicked: {
          if (root.guide === "waiting") root.submit("set_spatial_audio", {mode:"tracked"})
          else root.submit("spatial_calibrate", {action:root.guide === "ready" ? "guided" : "center"})
        }
      }
      Setting { key: "adaptive_volume" }
      PanelSeparator { visible: root.connected }
      Action {
        visible: root.connected
        text: root.t(root.expanded ? "less" : "more")
        iconText: root.expanded ? "" : ""
        onClicked: { root.expanded = !root.expanded; if (!root.expanded) root.api?.stopMeasure() }
      }
      Loader {
        width: parent.width
        active: root.expanded && root.connected && root.host.opened
        visible: active
        sourceComponent: Column {
          spacing: Style.space(6)
          Setting { key: "ear_detection" }
          Setting { key: "one_bud_anc" }
          PanelSectionHeader { visible: microphone.visible; text: root.t("microphone").toUpperCase() }
          Choices {
            id: microphone
            readonly property var keys: ["auto","right","left"]
            width: parent.width
            options: root.control && root.device.model_kind !== "airpods_max" && Number.isInteger(root.device.levels?.microphone) ? keys : []
            strings: root.strings
            current: keys[root.device?.levels?.microphone] || ""
            waiting: root.pending?.params.key === "microphone" ? keys[root.pending.params.value] : ""
            busy: !!root.pending
            onPicked: choice => root.submit("set_device_level", {key:"microphone",value:keys.indexOf(choice)})
          }
          PanelSectionHeader { visible: audioProfiles.visible; text: root.t("profile").toUpperCase() }
          Choices {
            id: audioProfiles
            width: parent.width
            options: ["a2dp","hfp"].includes(current) ? ["a2dp","hfp"] : []
            current: root.device?.audio_profile || ""
            waiting: root.pending?.params.profile || ""
            busy: !!root.pending
            strings: root.strings
            onPicked: choice => root.submit("set_audio_profile", {profile:choice})
          }
          FileView {
            id: prefs
            path: (Quickshell.env("XDG_DATA_HOME") || Quickshell.env("HOME") + "/.local/share") + "/auricle/desktop/preferences.json"
            watchChanges: true
            printErrors: false
            onFileChanged: reload()
          }
          PanelSectionHeader { visible: presets.count > 0; text: root.t("presets").toUpperCase() }
          Repeater {
            id: presets
            model: root.device && prefs.loaded ? Model.profiles(prefs.text().slice(0,65536),root.device) : []
            Action {
              required property var modelData
              text: root.t(modelData.name)
              selected: (!modelData.noise || modelData.noise === root.device?.noise_mode) &&
                        (!modelData.profile || modelData.profile === root.device?.audio_profile)
              onClicked: root.api.apply(modelData)
            }
          }
          Action {
            visible: root.control && !!root.device.heart_rate_service && !!root.device.capabilities?.heart_rate &&
              (!!root.api.measuring || !root.device.heart_rate_enabled)
            text: !root.api?.measuring ? root.t("measure") :
              (root.api.bpm ? root.api.bpm + " BPM · " : "") + root.t("stop")
            onClicked: root.api.measure()
          }
          Action {
            text: root.t(root.pending?.method === "disconnect_device" ? "disconnecting" : "disconnect")
            onClicked: root.toggleLink()
          }
        }
      }
    }
  }

  // Keep the controls in place so a retry hits the same button, even when
  // the user has scrolled down to a setting below the mode buttons.
  BorderSurface {
    id: feedback
    visible: root.connected && !root.api?.missingApp && !!root.api?.issue && root.api.issue !== "install"
    anchors.bottom: parent.bottom
    width: parent.width
    height: Math.max(message.implicitHeight, dismiss.height) + Style.space(14)
    color: Commons.Color.background
    radius: Style.cornerRadius
    borderSpec: Border.controlSpec("normal", Commons.Color.urgent, Commons.Color.accent)
    MouseArea {
      anchors.fill: parent
      onClicked: root.api.issue = ""
      cursorShape: Qt.PointingHandCursor
    }
    Copy {
      id: message
      anchors.verticalCenter: parent.verticalCenter
      x: Style.space(10)
      width: Math.max(0, dismiss.x - x - Style.space(6))
      text: root.t(root.api?.issue || "")
      Accessible.role: Accessible.StaticText
      Accessible.name: text
    }
    PanelActionButton {
      id: dismiss
      anchors.right: parent.right
      anchors.rightMargin: Style.space(6)
      anchors.verticalCenter: parent.verticalCenter
      iconText: "×"
      focusable: true
      tooltipText: root.t("dismiss")
      Accessible.role: Accessible.Button
      Accessible.name: tooltipText
      Accessible.onPressAction: clicked()
      onClicked: root.api.issue = ""
    }
  }
}
