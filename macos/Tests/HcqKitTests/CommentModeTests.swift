import Testing
@testable import HcqKit

@Suite struct CommentModeTests {
    @Test func rWithEmptyDraftFocusesInRejectMode() {
        var c = CommentController(mode: .none)
        #expect(c.onKey(.r, draft: "", negativeAction: "reject") == .focus)
        #expect(c.mode == .reject)
    }

    @Test func rWithDraftAnswersImmediately() {
        var c = CommentController(mode: .none)
        #expect(c.onKey(.r, draft: "理由", negativeAction: "reject") == .answer(action: "reject"))
        #expect(c.mode == .none)
    }

    @Test func rWithoutNegativeActionDoesNothing() {
        var c = CommentController(mode: .none)
        #expect(c.onKey(.r, draft: "", negativeAction: nil) == CommentEffect.none)
        #expect(c.mode == .none)
    }

    @Test func mFocusesOrReplies() {
        var c = CommentController(mode: .none)
        #expect(c.onKey(.m, draft: "  ", negativeAction: nil) == .focus)
        #expect(c.mode == .reply)
        var d = CommentController(mode: .none)
        #expect(d.onKey(.replyButton, draft: "返事", negativeAction: nil) == .reply)
    }

    @Test func cAndClickResetToNone() {
        var c = CommentController(mode: .reject)
        #expect(c.onKey(.c, draft: "", negativeAction: "x") == .focus)
        #expect(c.mode == .none)
        var d = CommentController(mode: .reply)
        _ = d.onKey(.click, draft: "", negativeAction: nil)
        #expect(d.mode == .none)
    }

    @Test func commandReturnInRejectAnswers() {
        var c = CommentController(mode: .reject)
        #expect(c.onKey(.commandReturn, draft: "理由", negativeAction: "reject") == .answer(action: "reject"))
    }

    @Test func commandReturnInReplyReplies() {
        var c = CommentController(mode: .reply)
        #expect(c.onKey(.commandReturn, draft: "返事", negativeAction: nil) == .reply)
    }

    @Test func commandReturnInNoneLeavesKeepingDraft() {
        var c = CommentController(mode: .none)
        #expect(c.onKey(.commandReturn, draft: "メモ", negativeAction: "x") == .leaveKeepingDraft(toast: true))
        #expect(c.onKey(.commandReturn, draft: " ", negativeAction: "x") == .leaveKeepingDraft(toast: false))
        #expect(c.mode == .none)
    }

    @Test func rejectWithoutNegativeActionFallsBackToLeave() {
        var c = CommentController(mode: .reject)
        #expect(c.onKey(.commandReturn, draft: "x", negativeAction: nil) == .leaveKeepingDraft(toast: true))
        #expect(c.mode == .none)
    }

    @Test func controlReturnSameAsCommandReturn() {
        for mode in [CommentMode.none, .reject, .reply] {
            var a = CommentController(mode: mode), b = CommentController(mode: mode)
            #expect(a.onKey(.commandReturn, draft: "x", negativeAction: "n")
                == b.onKey(.controlReturn, draft: "x", negativeAction: "n"))
            #expect(a.mode == b.mode)
        }
    }

    @Test func escapeLeaves() {
        var c = CommentController(mode: .reject)
        #expect(c.onKey(.escape, draft: "書きかけ", negativeAction: "n") == .leave)
        #expect(c.mode == .none)
        var d = CommentController(mode: .reply)
        d.leave()
        #expect(d.mode == .none)
    }
}
