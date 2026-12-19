pragma ComponentBehavior: Bound
import QtQuick
import QtQuick.Shapes

// The two earpieces share the outline used by Auricle's desktop icon.
Item {
  id: root
  required property color ink
  implicitWidth: 24
  implicitHeight: 24
  Repeater {
    model: 2
    Shape {
      id: ear
      required property int index
      width: 24
      height: 24
      anchors.centerIn: parent
      transform: Scale {
        origin.x: 12
        origin.y: 12
        xScale: (ear.index ? -1 : 1) * root.width / 24
        yScale: root.height / 24
      }
      ShapePath {
        strokeWidth: -1
        fillColor: root.ink
        fillRule: ShapePath.OddEvenFill
        PathSvg {
          path: "M8 4 C3 1 -1 6 1.5 11 L6 21 Q7 23 9.5 21 L6 12 Q8 12 8 11 Z M3 6 Q5 4 5 6 L4 8 Q2 9 2 7 Z M9.4 4.6 Q13 7.5 9.4 10.4 Z"
        }
      }
    }
  }
}
