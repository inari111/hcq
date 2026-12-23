import CoreGraphics
import Testing
@testable import HcqKit

@Suite(.timeLimit(.minutes(1))) struct CommentModeTests {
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

    // 押しっぱなしの ⌘/Ctrl+Return と Esc は 1 回として扱う。最初の POST がすぐ失敗しても、続く repeat で送り直さない（設計 7.1）
    @Test func repeatedReturnOrEscapeDoesNothing() {
        for key in [CommentKey.commandReturn, .controlReturn, .escape] {
            for mode in [CommentMode.none, .reject, .reply] {
                var c = CommentController(mode: mode)
                #expect(c.onKey(key, draft: "理由", negativeAction: "reject", isRepeat: true) == CommentEffect.none)
                #expect(c.mode == mode)
            }
        }
        // 押しっぱなしでない 1 回目は、今までどおり送る
        var c = CommentController(mode: .reject)
        #expect(c.onKey(.commandReturn, draft: "理由", negativeAction: "reject", isRepeat: false) == .answer(action: "reject"))
    }

    // 欄の外のクリックで欄を出る。欄の中のクリックと、欄にフォーカスが無いときのクリックでは出ない（設計 8.5）
    @Test func clickOutsideFocusedFieldLeaves() {
        let field = CGRect(x: 100, y: 20, width: 300, height: 96)
        #expect(CommentController.clickLeavesField(fieldFocused: true, fieldFrame: field, click: CGPoint(x: 50, y: 300)))
        #expect(CommentController.clickLeavesField(fieldFocused: true, fieldFrame: field, click: CGPoint(x: 410, y: 60)))
        #expect(!CommentController.clickLeavesField(fieldFocused: true, fieldFrame: field, click: CGPoint(x: 200, y: 60)))
        #expect(!CommentController.clickLeavesField(fieldFocused: false, fieldFrame: field, click: CGPoint(x: 50, y: 300)))
    }

    // 回答か返事を送れたら、その項目の欄を出る。別の項目の欄で書いている途中なら、フォーカスを外さない。
    // 外すと、続けて打った文字が 1 文字のキーとして効き、その項目に回答が送られる（app.js:262-263）
    @Test func leavesOnlyThePostedItemsFieldAfterPost() {
        let posted = ItemKey(org: "alpha", id: "i1"), other = ItemKey(org: "alpha", id: "i2")
        #expect(CommentController.leavesFieldAfterPost(fieldFocused: true, fieldItem: posted, posted: posted))
        #expect(!CommentController.leavesFieldAfterPost(fieldFocused: true, fieldItem: other, posted: posted))
        #expect(!CommentController.leavesFieldAfterPost(fieldFocused: true, fieldItem: nil, posted: posted))
        #expect(!CommentController.leavesFieldAfterPost(fieldFocused: false, fieldItem: posted, posted: posted))
    }
}
