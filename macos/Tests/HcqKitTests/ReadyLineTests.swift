import Testing
@testable import HcqKit

@Suite(.timeLimit(.minutes(1))) struct ReadyLineTests {
    private let token = "0123456789abcdef0123456789abcdef"

    private func line(event: String = "hcq.ready", proto: Int = 1, port: Int = 52341, token: String? = nil) -> String {
        #"{"event":"\#(event)","protocol":\#(proto),"port":\#(port),"token":"\#(token ?? self.token)","queue":"/tmp/q"}"#
    }

    @Test func parsesValidLine() {
        #expect(ReadyLine.parse(line()) == ReadyLine(port: 52341, token: token, queue: "/tmp/q"))
    }

    @Test func rejectsInvalidLines() {
        #expect(ReadyLine.parse(line(proto: 2)) == nil)
        #expect(ReadyLine.parse(line(port: 0)) == nil)
        #expect(ReadyLine.parse(line(port: 65536)) == nil)
        #expect(ReadyLine.parse(line(token: String(token.dropLast()))) == nil)
        #expect(ReadyLine.parse(line(token: token.uppercased())) == nil)
        #expect(ReadyLine.parse(line(event: "hcq.other")) == nil)
        #expect(ReadyLine.parse("noise") == nil)
        #expect(ReadyLine.parse("") == nil)
    }
}
