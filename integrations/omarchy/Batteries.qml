pragma ComponentBehavior: Bound
import QtQuick
import qs.Commons
import qs.Commons as Commons
import "Model.js" as Model

Row {
  id: root
  readonly property var fonts: Style.font
  required property var device
  required property var strings
  required property int threshold
  readonly property string family: Model.art(device)
  readonly property var parts: Model.parts(device)
  Repeater {
    model: root.parts
    Column {
      id: cell
      required property string modelData
      readonly property var reading: Model.battery(root.device, modelData)
      readonly property bool stowed: root.device?.ear?.[modelData] === "in_case"
      readonly property string caption: root.strings.t(root.family === "max" ? "headset" : modelData)
      readonly property string value: reading.level < 0 ? "—" : (reading.live ? "" : "~") + reading.level + "%"
      readonly property color ink: reading.live && reading.level <= root.threshold && !reading.charging
        ? Commons.Color.urgent : Commons.Color.foreground
      width: root.width / root.parts.length
      spacing: Style.space(3)
      Accessible.role: Accessible.StaticText
      Accessible.name: caption + " " + value + (reading.charging ? " " + root.strings.t("charging") : "")
      Item {
        width: parent.width
        height: Style.space(62)
        Image {
          anchors.centerIn: parent
          fillMode: Image.PreserveAspectFit
          height: parent.height - Style.space(6)
          width: parent.width * .78
          mipmap: true
          opacity: cell.stowed || !cell.reading.live ? .48 : 1
          scale: cell.stowed ? .8 : 1
          Behavior on opacity { NumberAnimation { duration: Style.duration(140) } }
          Behavior on scale { NumberAnimation { duration: Style.duration(180); easing.type: Easing.OutCubic } }
          source: {
            if (!root.family) return ""
            const base = "art/" + root.family + "/"
            if (root.family === "max") return base + "device.png"
            if (cell.modelData !== "case") return base + "bud-" + cell.modelData + ".png"
            const l = root.device.ear?.left === "in_case"
            const r = root.device.ear?.right === "in_case"
            return base + "case-" + (l && r ? "open" : l ? "left" : r ? "right" : "closed") + ".png"
          }
        }
        Text {
          visible: !root.family
          anchors.centerIn: parent
          font.family: Style.fontFamily
          font.pixelSize: root.fonts.display
          color: Commons.Color.foreground
          text: cell.modelData === "case" ? "󰁹" : "󰥰"
        }
      }
      Text {
        anchors.horizontalCenter: parent.horizontalCenter
        color: cell.ink
        font.family: Style.fontFamily
        font.bold: true
        font.pixelSize: root.fonts.title
        text: cell.value
        Text {
          anchors.left: parent.right
          anchors.verticalCenter: parent.verticalCenter
          font: parent.font
          color: Commons.Color.accent
          text: cell.reading.charging ? "󱐋" : ""
        }
      }
      Rectangle {
        anchors.horizontalCenter: parent.horizontalCenter
        width: Math.min(parent.width * .62, Style.space(65))
        height: Style.space(3)
        radius: Math.min(Style.cornerRadius, height / 2)
        color: Qt.alpha(Commons.Color.foreground, .16)
        opacity: cell.reading.live ? 1 : .45
        Rectangle {
          height: parent.height
          width: parent.width * Math.max(0, cell.reading.level) / 100
          radius: parent.radius
          color: cell.reading.level <= root.threshold ? cell.ink : Commons.Color.accent
        }
      }
      Text {
        width: parent.width
        horizontalAlignment: Text.AlignHCenter
        font.family: Style.fontFamily
        font.pixelSize: root.fonts.bodySmall
        color: Commons.Color.foreground
        textFormat: Text.PlainText
        text: cell.caption
      }
    }
  }
}
