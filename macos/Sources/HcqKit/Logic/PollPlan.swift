import Foundation

/// 読み直しの間隔（設計 8.7 節、app.js:1330-1340）。1 秒ごとに呼ぶ。
/// 進行中とボードは、子を読むのに hc か rex を呼ぶので、出している方だけ 10 秒にし、もう一方は 30 秒にする。
/// Web 版は 10 秒の刻みを数えるので、30 秒の回が 10 秒目から始まる。ここは秒を 30 で割って決める（設計の間隔どおり）。
public enum PollPlan {
    public static func due(at second: Int, view: AppView) -> Set<LoadGate.ResourceKind> {
        var s: Set<LoadGate.ResourceKind> = []
        if second % 3 == 0 { s.insert(.items) }
        let slow = second % 30 == 0
        let fast = second % 10 == 0
        if view == .board ? slow : fast { s.insert(.requests) }
        if view == .board ? fast : slow { s.insert(.board) }
        if slow { s.insert(.plans) }
        return s
    }
}
