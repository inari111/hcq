import Testing
@testable import HcqKit

@Suite struct PlanLabelsTests {
    @Test func places() {
        #expect(PlanLabels.place(makePlan(), showOrg: true) == "alpha · web · f")
        #expect(PlanLabels.place(makePlan("/p", ["repo": ""]), showOrg: false) == "- · f")
    }

    // app.js:895 の順。見つからない・読めないを、TODO の有無より先に見る
    @Test func subLines() {
        #expect(PlanLabels.subLine(makePlan("/p", ["missing": true, "error": "e", "has_todo": false])) == "見つからない")
        #expect(PlanLabels.subLine(makePlan("/p", ["error": "権限が無い", "has_todo": false])) == "読めない: 権限が無い")
        #expect(PlanLabels.subLine(makePlan("/p", ["has_todo": false])) == "TODO 節なし")
        #expect(PlanLabels.subLine(makePlan("/p", ["next": "段階 2"])) == "次: 段階 2")
        #expect(PlanLabels.subLine(makePlan()) == "TODO は全部済み")
    }

    @Test func counts() {
        #expect(PlanLabels.unfinishedCount([makePlan("/a"), makePlan("/b", ["finished": true])]) == 1)
    }

    @Test func tooManyNote() {
        #expect(PlanLabels.tooManyNote(makePlan("/p", ["too_many": true, "total": 12]))
            == "（TODO が多い: 12 行。段階か PR 1 本の粒度で 3〜7 行にする）")
        #expect(PlanLabels.tooManyNote(makePlan()) == "")
    }
}
