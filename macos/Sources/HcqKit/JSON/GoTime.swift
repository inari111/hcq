import Foundation

/// Go の time.Time（RFC3339Nano）を読む。小数秒は 0〜9 桁で変わり、
/// 標準のパーサーは桁数によって読めないことがあるので、小数部を切り出して秒に足す。
public enum GoTime {
    private static let style = Date.ISO8601FormatStyle(
        dateSeparator: .dash,
        dateTimeSeparator: .standard,
        timeSeparator: .colon,
        timeZoneSeparator: .colon,
        includingFractionalSeconds: false,
        timeZone: .gmt
    )

    public static func parse(_ s: String) -> Date? {
        var base = s
        var fraction = 0.0
        if let dot = s.firstIndex(of: ".") {
            let digits = s[s.index(after: dot)...].prefix { $0.isASCII && $0.isNumber }
            guard !digits.isEmpty, let f = Double("0." + digits) else { return nil }
            fraction = f
            let end = s.index(dot, offsetBy: digits.count + 1)
            base = String(s[..<dot]) + String(s[end...])
        }
        guard let date = try? Date(base, strategy: style) else { return nil }
        return date.addingTimeInterval(fraction)
    }
}
