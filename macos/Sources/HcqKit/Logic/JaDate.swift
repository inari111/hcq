import Foundation

/// ブラウザの ja-JP の日時と同じ形にする。Web 版と見比べられるようにするため（app.js:270、826-831）。
/// 時差は呼ぶたびに読む。アプリを開いたまま時差のある場所へ移っても、正しく出すため。
public enum JaDate {
    /// `toLocaleString("ja-JP")` と同じ形（例 2026/11/12 9:05:07）。
    public static func string(_ d: Date, timeZone: TimeZone = .current) -> String {
        let c = components(d, timeZone)
        return "\(c.year!)/\(c.month!)/\(c.day!) \(time(d, timeZone: timeZone))"
    }

    /// `toLocaleTimeString("ja-JP")` と同じ形（例 9:05:07）。
    public static func time(_ d: Date, timeZone: TimeZone = .current) -> String {
        let c = components(d, timeZone)
        return "\(c.hour!):\(pad(c.minute!)):\(pad(c.second!))"
    }

    static func components(_ d: Date, _ timeZone: TimeZone) -> DateComponents {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = timeZone
        return calendar.dateComponents([.year, .month, .day, .hour, .minute, .second], from: d)
    }

    static func pad(_ n: Int) -> String { n < 10 ? "0\(n)" : String(n) }
}
