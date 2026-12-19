pragma ComponentBehavior: Bound
import QtQuick
import QtQuick.Layouts
import Quickshell.Services.Mpris
import Quickshell.Services.Pipewire
import qs.Ui
import qs.Commons
import qs.Commons as Commons
import "Model.js" as Model

Column {
  id: root
  readonly property var fonts: Style.font
  required property var host
  required property var strings
  readonly property string address: host.service?.available && host.device?.connected ? host.device.address : ""
  readonly property var nodes: host.opened && address ? Pipewire.nodes.values : []
  readonly property var output: Model.sink(nodes, address)
  readonly property var players: host.opened && address ? Mpris.players.values : []
  readonly property var player: players.find(p => p.isPlaying) || players[0] || null
  // Only inspect metadata after the bound node is ready. Reject a stale
  // route even if the node name still contains the expected address.
  readonly property var audio: {
    if (!output?.ready) return null
    const actual = output.properties?.["api.bluez5.address"]
    if (actual && Model.address(actual) !== address) return null
    return output.audio
  }
  visible: !!audio || !!player
  spacing: Style.space(4)

  PwObjectTracker { objects: root.output ? [root.output] : [] }
  function volume(value, id) {
    if (id && id === address && audio && output === Model.sink(Pipewire.nodes.values,id))
      audio.volume = Math.max(0, Math.min(1, value))
  }
  RowLayout {
    visible: !!root.audio
    width: root.width
    spacing: Style.space(6)
    PanelActionButton {
      iconText: root.audio?.muted ? "󰖁" : "󰕾"
      tooltipText: root.strings.t(root.audio?.muted ? "unmute" : "mute")
      Accessible.role: Accessible.Button
      Accessible.name: tooltipText
      Accessible.onPressAction: clicked()
      focusable: true
      onClicked: if (root.audio) root.audio.muted = !root.audio.muted
    }
    PanelSlider {
      id: volumeSlider
      property string targetAddress: ""
      onDraggingChanged: if (dragging) targetAddress = root.address
      bar: root.host.bar
      Layout.fillWidth: true
      Layout.minimumWidth: 0
      value: Math.min(1,root.audio?.volume || 0)
      activeFocusOnTab: true
      Accessible.name: root.strings.t("volume")
      Accessible.role: Accessible.Slider
      knobColor: activeFocus ? Commons.Color.accent : Commons.Color.foreground
      Keys.onLeftPressed: root.volume(value - step, root.address)
      Keys.onRightPressed: root.volume(value + step, root.address)
      onMoved: v => root.volume(v, dragging ? targetAddress : root.address)
    }
    Text {
      Layout.preferredWidth: Style.space(38)
      horizontalAlignment: Text.AlignRight
      font.family: Style.fontFamily
      font.pixelSize: root.fonts.body
      color: Commons.Color.foreground
      text: Math.round((root.audio?.volume ?? 0) * 100) + "%"
    }
  }
  RowLayout {
    visible: !!root.player
    width: root.width
    spacing: Style.space(6)
    Text {
      Layout.fillWidth: true
      Layout.minimumWidth: 0
      elide: Text.ElideRight
      textFormat: Text.PlainText
      font.family: Style.fontFamily
      font.pixelSize: root.fonts.body
      color: Commons.Color.foreground
      text: Model.plain(root.player?.trackTitle || root.player?.identity)
    }
    Repeater {
      model: ["previous","togglePlaying","next"]
      PanelActionButton {
        required property int index
        required property string modelData
        visible: !!root.player?.[["canGoPrevious","canTogglePlaying","canGoNext"][index]]
        tooltipText: root.strings.t(modelData)
        iconText: ["󰒮",root.player?.isPlaying ? "󰏤" : "󰐊","󰒭"][index]
        focusable: true
        Accessible.role: Accessible.Button
        Accessible.name: tooltipText
        Accessible.onPressAction: clicked()
        onClicked: if (root.player) root.player[modelData]()
      }
    }
  }
}
