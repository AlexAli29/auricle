pragma ComponentBehavior: Bound
import QtQuick
import qs.Ui
import qs.Commons

Flow {
  id: root
  required property var strings
  required property var options
  required property string current
  property string waiting: ""
  property bool busy: false
  property int slots: options.length
  signal picked(string choice)
  visible: options.length > 0
  spacing: Style.space(4)
  readonly property int columns: width < Style.space(270) ? 1 : Math.max(1, slots)
  Repeater {
    model: root.options
    Button {
      required property string modelData
      required property int index
      text: root.strings.t(modelData)
      width: index === root.options.length - 1 && index % root.columns === 0
        ? root.width : Math.floor((root.width - root.spacing * (root.columns - 1)) / root.columns)
      height: Style.space(32)
      selected: modelData === root.current
      bordered: true
      focusable: true
      horizontalPadding: Style.space(4)
      iconText: modelData === root.waiting ? "󰔟" : selected ? "" : ""
      Accessible.name: text
      Accessible.role: Accessible.RadioButton
      Accessible.checked: selected
      Accessible.onPressAction: clicked()
      onClicked: if (!root.busy && !selected) root.picked(modelData)
    }
  }
}
