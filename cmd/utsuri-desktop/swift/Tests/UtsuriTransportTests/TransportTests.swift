import AppKit
import Testing
@testable import UtsuriTransport

private func state(_ generation: UInt64 = 7, visible: Bool = true, available: Bool = true,
                   active: Action = .none, volume: Double = 52) -> BarState {
    BarState(generation: generation, available: available, visible: visible, playing: true,
             previous: false, next: true, volume: volume, speed: "1.25×", tier: "修复线条",
             shaders: true, fullscreen: false, seekStep: 10, bottom: 24, active: active)
}

@Suite(.serialized)
@MainActor
struct TransportTests {
    private func checkBar(_ run: (Transport, NSWindow) throws -> Void) rethrows {
        _ = NSApplication.shared
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 900, height: 600),
                              styleMask: .borderless, backing: .buffered, defer: false)
        let parent = window.contentView!
        let player = Transport(parent: parent) { _, _, _, _, _, _, _, _ in }
        player.display(state())
        parent.layoutSubtreeIfNeeded()
        defer { player.detach() }
        try run(player, window)
    }

    @Test func nativeControlsAndGeometry() throws {
        try checkBar { player, window in
            let bar = player.bar
            #expect(bar.frame.midX == 450)
            #expect(bar.frame.width == 864)
            #expect(bar.frame.height == 112)
            #expect(player.controls.map(\.item) == [
                .seek, .mute, .volume, .speed, .previous, .rewind, .play, .forward,
                .next, .danmaku, .upscale, .tracks, .episodes, .fullscreen,
            ])
            #expect(player.controls.compactMap { $0 as? NSSlider }.count == 2)
            #expect(player.controls.compactMap { $0 as? NSButton }.count == 12)
            for control in player.controls {
                #expect(control.accessibilityLabel()?.isEmpty == false)
                #expect(player.body.bounds.contains(control.frame))
                for other in player.controls where control !== other {
                    #expect(!control.frame.intersects(other.frame))
                }
            }
            #expect(player.control(.play)?.frame.midX == player.body.bounds.midX)
            #expect(player.control(.previous)?.isEnabled == false)
            #expect(player.control(.next)?.isEnabled == true)
            let tier = try #require(player.control(.upscale) as? NSButton)
            #expect(tier.title == "修复线条")
            #expect(tier.frame.width >= tier.intrinsicContentSize.width)
            if #available(macOS 26.0, *),
               !NSWorkspace.shared.accessibilityDisplayShouldReduceTransparency,
               !NSWorkspace.shared.accessibilityDisplayShouldIncreaseContrast {
                let glass = try #require(bar.subviews.first as? NSGlassEffectView)
                #expect(glass.tintColor == nil)
                #expect(glass.style == .regular)
            }
            window.setContentSize(NSSize(width: 1440, height: 900))
            window.contentView?.layoutSubtreeIfNeeded()
            #expect(bar.frame.midX == 720)
        }
    }

    @Test func timeAndRange() {
        checkBar { player, _ in
            let slider = player.timeline
            #expect(!slider.isEnabled)
            #expect(player.remaining.stringValue == "–:––")
            player.setTime(position: 12_000_000_000, duration: 0, actual: 12_000_000_000)
            #expect(player.elapsed.stringValue == "0:12")
            #expect(!slider.isEnabled)
            player.setTime(position: 8_000_000_000, duration: 32_000_000_000, actual: 8_000_000_000)
            #expect(slider.isEnabled)
            #expect(slider.doubleValue == 8)
            #expect(slider.maxValue == 32)
            #expect(player.remaining.stringValue == "−0:24")
            let width = slider.frame.width
            player.setTime(position: 3_661_000_000_000, duration: 8_000_000_000_000, actual: 0)
            #expect(player.elapsed.stringValue == "1:01:01")
            #expect(player.remaining.stringValue == "−1:12:19")
            #expect(slider.frame.width < width)
            #expect(slider.step(116))
            #expect(slider.doubleValue == 3721)
            #expect(slider.step(115))
            #expect(slider.doubleValue == 0)
            #expect(player.volume.step(123))
            #expect(player.volume.doubleValue == 51)
        }
    }

    @Test func scrubbingIgnoresTicksAndLateReleases() {
        _ = NSApplication.shared
        let view = NSView(frame: NSRect(x: 0, y: 0, width: 1000, height: 640))
        var actions: [Int32] = []
        var positions: [Int64] = []
        let player = Transport(parent: view) { action, generation, value, _, _, _, _, _ in
            #expect(generation == 7)
            actions.append(action)
            if action == Action.seek.rawValue { positions.append(value) }
        }
        defer { player.detach() }
        player.display(state())
        let slider = player.timeline
        player.setTime(position: 0, duration: 32_000_000_000, actual: 0)
        player.track(slider) {
            slider.doubleValue = 17.5
            player.pressed(slider)
            player.setTime(position: 2_000_000_000, duration: 32_000_000_000, actual: 0)
            #expect(slider.doubleValue == 17.5)
        }
        #expect(actions == [16, 1, 16])
        player.track(slider) {
            player.display(state(8))
            player.setTime(position: 4_000_000_000, duration: 90_000_000_000, actual: 0)
            slider.doubleValue = 30
            player.pressed(slider)
        }
        #expect(positions == [17_500_000_000])
        #expect(slider.doubleValue == 4)
    }

    @Test func fastDragUsesReleasePositionAndGrip() {
        checkBar { player, window in
            let slider = player.timeline
            player.setTime(position: 8_000_000_000, duration: 32_000_000_000, actual: 8_000_000_000)
            let thumb = slider.knob
            #expect(thumb.width > 0)
            let start = NSPoint(x: thumb.midX + 3, y: thumb.midY)
            let end = NSPoint(x: slider.travel.midX + 3, y: thumb.midY)
            player.track(slider) {
                slider.doubleValue = 11
                slider.finishDrag(from: start, thumb: thumb, to: end)
                #expect(slider.doubleValue == 16)
                #expect(window.firstResponder === slider)
            }
            let volume = player.volume
            player.track(volume) {
                volume.finishDrag(from: .zero, thumb: volume.knob, to: NSPoint(x: 200, y: 10))
            }
            #expect(volume.doubleValue == 100)
            #expect(window.firstResponder === volume)
            player.moved(to: NSPoint(x: slider.frame.midX, y: slider.frame.midY))
            #expect(player.hint.label.stringValue == "0:16　往后 0:08")
            player.moved(to: NSPoint(x: slider.frame.minX, y: slider.frame.midY))
            #expect(player.hint.label.stringValue == "0:00　往前 0:08")
        }
    }

    @Test func controlsGiveTheFirstPressToTheMovie() {
        let bar = BarView(frame: NSRect(x: 10, y: 10, width: 864, height: 112))
        let point = NSPoint(x: bar.frame.midX, y: bar.frame.midY)
        bar.interactive = true
        bar.alphaValue = 0.25
        #expect(bar.hitTest(point) == nil)
        bar.alphaValue = 1
        #expect(bar.hitTest(point) === bar)
        bar.interactive = false
        #expect(bar.hitTest(point) == nil)
    }

    @Test func idlePanelsAndRemoval() {
        checkBar { player, window in
            let parent = window.contentView!
            player.focus(.previous)
            #expect(window.firstResponder === player.control(.rewind))
            player.showHint("弹幕", at: 820)
            #expect(player.hint.superview === parent)
            player.display(state(active: .episodes))
            #expect(player.hint.superview == nil)
            player.moved(to: NSPoint(x: 400, y: 82))
            #expect(player.hint.superview == nil)
            player.display(state(visible: false))
            #expect(player.bar.hitTest(NSPoint(x: 450, y: 45)) == nil)
            #expect(!player.bar.isHidden)
            #expect(window.firstResponder !== player.control(.rewind))
            player.display(state(visible: false, available: false))
            #expect(player.bar.isHidden)
            player.detach()
            #expect(player.bar.superview == nil)
            player.display(state(9))
            #expect(parent.subviews.filter { $0 === player.bar }.count == 1)
        }
    }
}
