import Foundation
import Security

// Security may keep the login prompt open past a cancel or window close.
// A serial queue owns all system calls. Only the waiting worker has a strong
// reference to the request while the prompt is up, so a canceled read cannot
// retain the result or write through a Go pointer.
final class DandanplayRead: @unchecked Sendable {
    enum Result: Sendable {
        case item(Data)
        case failure(Int32)
    }

    private static let queue = DispatchQueue(label: "utsuri.danmaku.keychain")
    private let ready = DispatchSemaphore(value: 0)
    // One writer, one reader. The semaphore publishes the result.
    private var result: Result = .failure(0)

    init(lookup: @escaping @Sendable () -> Result) {
        Self.queue.async { [weak self] in
            guard self != nil else { return }
            let response = lookup()
            guard let self else { return }
            result = response
            ready.signal()
        }
    }

    func wait(_ output: UnsafeMutablePointer<UInt8>, _ capacity: Int32) -> Int32 {
        guard ready.wait(timeout: .now() + .milliseconds(50)) == .success else { return -4 }
        switch result {
        case let .failure(code): return code
        case let .item(value):
            guard !value.isEmpty, value.count <= capacity else { return -3 }
            value.copyBytes(to: output, count: value.count)
            return Int32(value.count)
        }
    }
}

@_cdecl("utsuri_dandanplay_start")
public func startDandanplayRead() -> UnsafeMutableRawPointer {
    Unmanaged.passRetained(DandanplayRead(lookup: loginItem)).toOpaque()
}

@_cdecl("utsuri_dandanplay_wait")
public func waitDandanplayRead(_ handle: UnsafeMutableRawPointer, _ output: UnsafeMutablePointer<UInt8>, _ capacity: Int32) -> Int32 {
    Unmanaged<DandanplayRead>.fromOpaque(handle).takeUnretainedValue().wait(output, capacity)
}

@_cdecl("utsuri_dandanplay_release")
public func releaseDandanplayRead(_ handle: UnsafeMutableRawPointer) {
    Unmanaged<DandanplayRead>.fromOpaque(handle).release()
}

// Match only the dev launcher's existing generic password in the login keychain.
private func loginItem() -> DandanplayRead.Result {
    autoreleasepool {
        var login: SecKeychain?
        let path = FileManager.default.homeDirectoryForCurrentUser
            .appendingPathComponent("Library/Keychains/login.keychain-db").path
        // This legacy file-based keychain needs an explicit search list.
        // The default list can include unrelated keychains.
        guard SecKeychainOpen(path, &login) == errSecSuccess, let login else { return .failure(0) }
        let query: [CFString: Any] = [
            kSecClass: kSecClassGenericPassword,
            kSecAttrService: "Utsuri.DandanPlay",
            kSecAttrAccount: "utsuri",
            kSecMatchSearchList: [login],
            kSecMatchLimit: kSecMatchLimitOne,
            kSecReturnData: true,
        ]
        var item: CFTypeRef?
        switch SecItemCopyMatching(query as CFDictionary, &item) {
        case errSecItemNotFound: return .failure(-1)
        case errSecUserCanceled, errSecAuthFailed: return .failure(-2)
        case errSecSuccess:
            guard let data = item as? Data else { return .failure(-3) }
            return .item(data)
        default: return .failure(0)
        }
    }
}
