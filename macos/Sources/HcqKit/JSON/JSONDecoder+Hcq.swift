import Foundation

extension JSONDecoder {
    /// API の JSON 用。時刻は GoTime で読み、読めなければ DecodingError にする。
    /// キー名は snake_case なので、変換せず各型の CodingKeys で合わせる。
    public static var hcq: JSONDecoder {
        let d = JSONDecoder()
        d.dateDecodingStrategy = .custom { decoder in
            let s = try decoder.singleValueContainer().decode(String.self)
            guard let date = GoTime.parse(s) else {
                throw DecodingError.dataCorrupted(
                    .init(codingPath: decoder.codingPath, debugDescription: "時刻を読めない: \(s)"))
            }
            return date
        }
        return d
    }
}

extension KeyedDecodingContainer {
    /// Go の omitempty で欄が無い（または null の）ときに、既定の値を使う。
    func value<T: Decodable>(_ key: Key, default fallback: T) throws -> T {
        try decodeIfPresent(T.self, forKey: key) ?? fallback
    }
}
