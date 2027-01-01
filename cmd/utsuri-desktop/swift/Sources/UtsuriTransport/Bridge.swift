import AppKit

// Keep the raw values in sync with desktop.BarAction. Tags double as
// the keyboard order of the two rows, independent of z order.
enum Action: Int32, Decodable {
    case none = 0
    case seek, mute, volume, speed, previous, rewind, play, forward, next
    case danmaku, upscale, tracks, episodes, fullscreen
    case activity, tracking, backFocus, blur
    case dismiss, episode, version
    case showDanmaku, danmakuArea, danmakuScale, danmakuOpacity, danmakuFixed, danmakuMerge
    case danmakuCandidate, danmakuSearch, danmakuRefresh, danmakuRestore, danmakuSettings
}

struct BarState: Decodable {
    let generation: UInt64
    let available, visible, playing, previous, next: Bool
    let volume: Double
    let speed, tier: String
    let shaders, fullscreen: Bool
    let seekStep: Int
    let bottom: CGFloat
    let active: Action
}

public typealias Send = @convention(c) (Int32, UInt64, Int64, Int32, Int32, Int32, Int32, UInt64) -> Void

@MainActor
@_cdecl("utsuri_bar_create_v2")
public func create(_ rawWindow: UnsafeMutableRawPointer, _ send: @escaping Send) -> UnsafeMutableRawPointer? {
    let window = Unmanaged<NSWindow>.fromOpaque(rawWindow).takeUnretainedValue()
    guard let parent = window.contentView else { return nil }
    return Unmanaged.passRetained(Transport(parent: parent, send: send)).toOpaque()
}

@MainActor
private func transport(_ handle: UnsafeMutableRawPointer) -> Transport {
    Unmanaged<Transport>.fromOpaque(handle).takeUnretainedValue()
}

@MainActor
@_cdecl("utsuri_bar_display")
public func display(_ handle: UnsafeMutableRawPointer, _ json: UnsafePointer<CChar>) -> Bool {
    let data = Data(bytes: json, count: strlen(json))
    guard let state = try? JSONDecoder().decode(BarState.self, from: data) else { return false }
    transport(handle).display(state)
    return true
}

@MainActor
@_cdecl("utsuri_bar_popover")
public func popover(_ handle: UnsafeMutableRawPointer, _ json: UnsafePointer<CChar>) -> Bool {
    let data = Data(bytes: json, count: strlen(json))
    guard let state = try? JSONDecoder().decode(PopoverState.self, from: data) else { return false }
    return transport(handle).present(state)
}

@MainActor
@_cdecl("utsuri_bar_time")
public func setTime(_ handle: UnsafeMutableRawPointer, _ now: Int64, _ duration: Int64, _ actual: Int64) {
    transport(handle).setTime(position: now, duration: duration, actual: actual)
}

@MainActor
@_cdecl("utsuri_bar_focus")
public func focus(_ handle: UnsafeMutableRawPointer, _ action: Int32) {
    transport(handle).focus(Action(rawValue: action) ?? .none)
}

@MainActor
@_cdecl("utsuri_bar_detach")
public func detach(_ handle: UnsafeMutableRawPointer) {
    transport(handle).detach()
}

@MainActor
@_cdecl("utsuri_bar_release")
public func release(_ handle: UnsafeMutableRawPointer) {
    Unmanaged<Transport>.fromOpaque(handle).takeRetainedValue().detach()
}
