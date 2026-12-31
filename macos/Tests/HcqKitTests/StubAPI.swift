import Foundation
import os
@testable import HcqKit

/// 応答を差し替えられ、呼ばれた順を記録する HcqAPI。
final class StubAPI: HcqAPI, @unchecked Sendable {
    private let lock = OSAllocatedUnfairLock()
    private var _calls: [String] = []
    var calls: [String] { lock.withLock { _calls } }
    func count(_ name: String) -> Int { calls.filter { $0 == name }.count }

    var itemsHandler: @Sendable (String?, Bool) async -> Result<ItemsResponse, APIError> = { _, _ in .failure(.transport("未設定")) }
    var itemHandler: @Sendable (ItemKey) async -> Result<ItemDetail, APIError> = { _ in .failure(.transport("未設定")) }
    var answerHandler: @Sendable (ItemKey, String, String?, String, Int) async -> Result<Item, APIError> = { _, _, _, _, _ in .failure(.transport("未設定")) }
    var replyHandler: @Sendable (ItemKey, String) async -> Result<Item, APIError> = { _, _ in .failure(.transport("未設定")) }
    var snoozeHandler: @Sendable (ItemKey, Int) async -> Result<Item, APIError> = { _, _ in .failure(.transport("未設定")) }
    var brainHandler: @Sendable (ItemKey) async -> Result<Item, APIError> = { _ in .failure(.transport("未設定")) }
    var redeliverHandler: @Sendable (ItemKey) async -> Result<Item, APIError> = { _ in .failure(.transport("未設定")) }

    var requestsHandler: @Sendable (String?, Bool) async -> Result<RequestsResponse, APIError> = { _, _ in .failure(.transport("未設定")) }
    var closeHandler: @Sendable (String, String) async -> Result<Request, APIError> = { _, _ in .failure(.transport("未設定")) }
    var redeliverRequestHandler: @Sendable (String, String) async -> Result<Request, APIError> = { _, _ in .failure(.transport("未設定")) }
    var plansHandler: @Sendable (String?, Bool) async -> Result<PlansResponse, APIError> = { _, _ in .failure(.transport("未設定")) }
    var boardHandler: @Sendable (String?) async -> Result<BoardResponse, APIError> = { _ in .failure(.transport("未設定")) }

    private func record(_ s: String) { lock.withLock { _calls.append(s) } }
    private func unwrap<T>(_ r: Result<T, APIError>) throws(APIError) -> T {
        switch r { case .success(let v): return v; case .failure(let e): throw e }
    }

    func items(org: String?, all: Bool) async throws(APIError) -> ItemsResponse {
        record("items"); return try unwrap(await itemsHandler(org, all))
    }
    func item(_ key: ItemKey) async throws(APIError) -> ItemDetail {
        record("item"); return try unwrap(await itemHandler(key))
    }
    func answer(_ key: ItemKey, action: String, choice: String?, comment: String, seen: Int) async throws(APIError) -> Item {
        record("answer"); return try unwrap(await answerHandler(key, action, choice, comment, seen))
    }
    func reply(_ key: ItemKey, comment: String) async throws(APIError) -> Item {
        record("reply"); return try unwrap(await replyHandler(key, comment))
    }
    func snooze(_ key: ItemKey, minutes: Int) async throws(APIError) -> Item {
        record("snooze"); return try unwrap(await snoozeHandler(key, minutes))
    }
    func toggleBrain(_ key: ItemKey) async throws(APIError) -> Item {
        record("brain"); return try unwrap(await brainHandler(key))
    }
    func redeliverItem(_ key: ItemKey) async throws(APIError) -> Item {
        record("redeliver"); return try unwrap(await redeliverHandler(key))
    }
    func requests(org: String?, all: Bool) async throws(APIError) -> RequestsResponse {
        record("requests"); return try unwrap(await requestsHandler(org, all))
    }
    func closeRequest(org: String, id: String) async throws(APIError) -> Request {
        record("close"); return try unwrap(await closeHandler(org, id))
    }
    func redeliverRequest(org: String, id: String) async throws(APIError) -> Request {
        record("redeliverRequest"); return try unwrap(await redeliverRequestHandler(org, id))
    }
    func plans(org: String?, all: Bool) async throws(APIError) -> PlansResponse {
        record("plans"); return try unwrap(await plansHandler(org, all))
    }
    func board(org: String?) async throws(APIError) -> BoardResponse {
        record("board"); return try unwrap(await boardHandler(org))
    }
    func evidenceURL(_ key: ItemKey, name: String) -> URL { URL(string: "http://127.0.0.1:1/\(key.org)/\(key.id)/\(name)")! }
}

/// 開けるまで待たせる。POST の応答を遅らせて、送り中の状態を作るため。
actor TestGate {
    private var opened = false
    private var waiters: [CheckedContinuation<Void, Never>] = []
    func wait() async {
        if opened { return }
        await withCheckedContinuation { waiters.append($0) }
    }
    func open() {
        opened = true
        waiters.forEach { $0.resume() }
        waiters = []
    }
}
