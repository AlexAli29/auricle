pragma ComponentBehavior: Bound
import QtQuick
import Quickshell
import qs.Ui
import qs.Commons
import "Model.js" as Model

Panel {
  id: root
  moduleName: "io.github.alexali29.auricle"
  ipcTarget: moduleName
  implicitWidth: button.implicitWidth
  implicitHeight: button.implicitHeight
  readonly property var service: bar?.shell?.serviceFor(moduleName) ?? null
  readonly property var device: service?.device
  readonly property int charge: Model.minimum(device)
  readonly property bool showValue: setting("showPercentage", false) && !button.vertical
  readonly property real openPanelIndicatorWidth: showValue ? button.paintedContentWidth : 0
  Translations { id: words; directory: Qt.resolvedUrl("i18n") }

  function hint() {
    if (!service?.available) return "Auricle · " + words.t(service?.status || "offline")
    if (!device) return words.t("empty")
    const lines = [device.name.replace(/</g, "‹").replace(/>/g, "›")]
    if (!device.connected) lines.push(words.t("disconnected"))
    else {
      const levels = Model.parts(device).map(k => {
        const b = Model.battery(device,k)
        return words.t(device.model_kind === "airpods_max" ? "headset" : k) + " " +
          (b.level < 0 ? "—" : (b.live ? "" : "~") + b.level + "%" + (b.charging ? " ⚡" : ""))
      })
      lines.push(levels.join("  ·  "))
      lines.push(words.t(!device.aap_connected ? "limited" :
        Model.modes(device).includes(device.noise_mode) ? device.noise_mode : "connected"))
      if (showValue && charge >= 0 && device.model_kind !== "airpods_max") lines.push(words.t("minimum"))
    }
    return lines.join("\n")
  }
  BarIconButton {
    id: button
    anchors.fill: parent
    bar: root.bar
    iconComponent: PodsIcon { ink: button.active ? button.activeColor : button.foreground }
    dimmed: !root.device?.connected
    active: root.charge >= 0 && root.charge <= root.service.threshold
    labelText: !root.showValue ? "" : (root.charge < 0 ? "  — " : (root.charge + "%").padStart(4, " "))
    tooltipText: root.hint()
    Accessible.name: tooltipText
    Accessible.role: Accessible.Button
    Accessible.onPressAction: root.toggle()
    onPressed: b => { if (b === Qt.LeftButton) root.toggle() }
  }
  KeyboardPanel {
    id: panel
    anchorItem: button
    owner: root
    bar: root.bar
    open: root.opened
    // A third-party bar facade only knows its own click targets. Let
    // the host bar deliver presses to its other widgets directly.
    mask: Region {
      x: panel.barPos === "left" ? panel.barThickness : 0
      y: panel.barPos === "top" ? panel.barThickness : 0
      width: Math.max(0, panel.screenW - (button.vertical ? panel.barThickness : 0))
      height: Math.max(0, panel.screenH - (button.vertical ? 0 : panel.barThickness))
    }
    focusTarget: panel.loadedContent
    contentWidth: fittedContentWidth(Style.space(380))
    contentHeight: fittedContentHeight(loadedContentHeight, Style.space(640))
    content: Controls {
      host: root
      strings: words
      anchors.fill: parent
    }
  }
}
