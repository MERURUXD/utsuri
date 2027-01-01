import AppKit
import Testing
@testable import UtsuriTransport

struct PopoverModelTests {
    @Test func bridgeValues() throws {
        let actions: [Action] = [
            .dismiss, .episode, .version, .showDanmaku, .danmakuArea, .danmakuScale,
            .danmakuOpacity, .danmakuFixed, .danmakuMerge, .danmakuCandidate,
            .danmakuSearch, .danmakuRefresh, .danmakuRestore, .danmakuSettings,
        ]
        #expect(actions.map(\.rawValue) == Array(Int32(19)...Int32(32)))
        let data = Data("""
        {"generation":51,"id":91,"episodes":{"message":"","versions":[
          {"id":102,"title":"甲组","detail":"1080p","current":true,"available":true},
          {"id":103,"title":"乙组","detail":"硬盘未连接","current":false,"available":false}
        ],"rows":[
          {"id":4201,"name":"第 1 集","title":"星光","current":true,"watched":true,"unavailable":""},
          {"id":4202,"name":"第 2 集","title":"","current":false,"watched":false,"unavailable":"文件缺失"}
        ]}}
        """.utf8)
        let state = try JSONDecoder().decode(PopoverState.self, from: data)
        #expect(state.id == 91 && state.generation == 51 && state.action == .episodes)
        let list = try #require(state.episodes)
        #expect(list.initialRow == 0)
        #expect(list.versions[0].id == 102 && !list.versions[1].available)
        #expect(list.rows[0].label == "第 1 集，星光，正在播放，看过")
        #expect(list.rows[1].label == "第 2 集，文件缺失")
        #expect(PopoverState(id: 1, generation: 1, episodes: nil, danmaku: nil).action == nil)
    }

    @Test func commentPayload() throws {
        let data = Data("""
        {"generation":9,"id":7,"danmaku":{"show":true,"area":50,"scale":100,
          "opacity":85,"fixed":true,"merge":false,"title":"未匹配到弹幕","detail":"",
          "failure":"","loading":false,"online":true,"refresh":true,"manual":false,
          "candidates":[{"key":15,"label":"星海 第 1 集 · 弹弹play"},{"key":16,"label":"星海 第 1 集 · B 站"}]}}
        """.utf8)
        let state = try JSONDecoder().decode(PopoverState.self, from: data)
        #expect(state.action == .danmaku)
        #expect(state.danmaku?.candidates?.map(\.key) == [15, 16])
        #expect(state.danmaku?.opacity == 85)
    }

    @Test func skipUnavailableAndPageThroughLongSeries() {
        let list = episodes(128, current: 97, missing: [0, 96, 98, 99, 106, 127])
        #expect(list.initialRow == 97)
        #expect(list.destination(126, from: 97, page: 9) == 95)
        #expect(list.destination(125, from: 97, page: 9) == 100)
        #expect(list.destination(115, from: 97, page: 9) == 1)
        #expect(list.destination(119, from: 97, page: 9) == 126)
        #expect(list.destination(116, from: 97, page: 9) == 88)
        #expect(list.destination(121, from: 97, page: 9) == 107)
        #expect(list.destination(121, from: 125, page: 9) == 126)
        #expect(list.destination(125, from: 126, page: 9) == nil)
        #expect(list.destination(126, from: 1, page: 9) == nil)
        let unavailable = episodes(3, current: 1, missing: [0, 1, 2])
        #expect(unavailable.initialRow == nil)
        #expect(unavailable.destination(121, from: -1, page: 9) == nil)
        #expect(episodes(0).destination(115, from: -1, page: 9) == nil)
    }
}

private func episodes(_ count: Int, current: Int = 0, missing: Set<Int> = []) -> EpisodeList {
    let rows = (0..<count).map { i in
        EpisodeList.Row(id: Int64(800 + i), name: "第 \(i + 1) 集", title: "星海",
                        current: i == current, watched: i < current, unavailable: missing.contains(i) ? "无文件" : "")
    }
    return EpisodeList(message: "", versions: [], rows: rows)
}

@Suite(.serialized)
@MainActor
struct PopoverControlTests {
    private func checkControls(_ panel: PlaybackPanel) {
        panel.view.layoutSubtreeIfNeeded()
        let visible = panel.controls.filter { !$0.isHiddenOrHasHiddenAncestor }
        let rects = visible.map { $0.convert($0.bounds, to: panel.view) }
        for (i, control) in visible.enumerated() {
            let frame = rects[i]
            #expect(control.accessibilityLabel()?.isEmpty == false)
            #expect(frame.height > 0 && frame.width > 0)
            #expect(panel.view.bounds.contains(frame), "\(control.item), stack \(String(describing: panel.view.subviews.first?.frame))")
            if control.isEnabled { #expect(control.acceptsFirstResponder) }
            for other in rects.prefix(i) {
                #expect(!other.intersects(frame))
            }
        }
    }

    private func host(_ parent: NSView, action: Action, receive: @escaping (Action, Int64, UInt64) -> Void) -> Transport {
        let player = Transport(parent: parent) { raw, generation, value, _, _, _, _, id in
            #expect(generation == 7)
            receive(Action(rawValue: raw) ?? .none, value, id)
        }
        player.display(BarState(generation: 7, available: true, visible: true, playing: true,
                                previous: true, next: true, volume: 51, speed: "1×", tier: "关闭",
                                shaders: true, fullscreen: false, seekStep: 10, bottom: 20, active: action))
        return player
    }

    @Test func shortSeasonsFitWithoutScrolling() throws {
        let parent = NSView(frame: NSRect(x: 0, y: 0, width: 900, height: 600))
        let player = host(parent, action: .episodes) { _, _, _ in }
        defer { player.detach() }
        let panel = EpisodePanel(host: player, id: 37, trigger: .episodes)
        for count in [1, 10, 4] {
            let list = episodes(count, current: 0, missing: [])
            panel.update(PopoverState(id: 37, generation: 7, episodes: list, danmaku: nil))
            panel.view.layoutSubtreeIfNeeded()
            let table = panel.table
            let scroll = try #require(table.enclosingScrollView)
            let last = table.rect(ofRow: count - 1)
            #expect(last.maxY <= scroll.contentSize.height)
            #expect(table.frame.height <= scroll.contentSize.height)
        }
    }

    @Test func episodesKeepKeyboardPositionUntilActivation() throws {
        let parent = NSView(frame: NSRect(x: 0, y: 0, width: 900, height: 600))
        var actions: [Int64] = []
        let player = host(parent, action: .episodes) { action, value, id in
            #expect(action == .episode && id == 53)
            actions.append(value)
        }
        defer { player.detach() }
        let panel = EpisodePanel(host: player, id: 53, trigger: .episodes)
        let value = PopoverState(id: 53, generation: 7, episodes: episodes(90, current: 73, missing: [74]), danmaku: nil)
        panel.update(value)
        #expect(!player.present(value))
        #expect(player.popover == nil)
        let popup = NSPopover()
        popup.contentViewController = panel
        player.popover = popup
        #expect(panel.table.selectedRow == 73)
        #expect(panel.table.visibleRect.contains(panel.table.rect(ofRow: 73)))
        #expect(panel.versions.isHidden)
        #expect(panel.tabTarget(from: panel.table, reverse: true) == nil)
        #expect(!panel.tableView(panel.table, shouldSelectRow: 74))
        #expect(panel.keyDown(125, on: panel.table))
        #expect(panel.table.selectedRow == 75)
        panel.update(value)
        #expect(panel.table.selectedRow == 75 && actions.isEmpty)
        #expect(panel.keyDown(36, on: panel.table))
        #expect(actions == [875])
        player.detach()
        panel.emit(.episode, 801)
        #expect(actions == [875])
        #expect(player.popover == nil)
    }

    @Test func pressingAnAccessibleCellDoesNotPlayTheKeyboardSelection() throws {
        let parent = NSView(frame: NSRect(x: 0, y: 0, width: 900, height: 600))
        var actions: [Int64] = []
        let player = host(parent, action: .episodes) { action, value, id in
            #expect(action == .episode && id == 37)
            actions.append(value)
        }
        defer { player.detach() }
        let panel = EpisodePanel(host: player, id: 37, trigger: .episodes)
        let popup = NSPopover()
        popup.contentViewController = panel
        player.popover = popup
        panel.update(PopoverState(id: 37, generation: 7, episodes: episodes(4, missing: [2]), danmaku: nil))
        #expect(panel.table.selectedRow == 0)
        let other = try #require(panel.tableView(panel.table, viewFor: nil, row: 1))
        let missing = try #require(panel.tableView(panel.table, viewFor: nil, row: 2))
        #expect(other.accessibilityPerformPress())
        #expect(!missing.accessibilityPerformPress())
        panel.update(PopoverState(id: 37, generation: 7, episodes: episodes(1), danmaku: nil))
        #expect(!other.accessibilityPerformPress())
        #expect(actions == [801])
    }

    @Test func versionsKeepTheirFileIDsAndDisabledState() throws {
        let parent = NSView(frame: NSRect(x: 0, y: 0, width: 900, height: 600))
        var choices: [Int64] = []
        let player = host(parent, action: .episodes) { action, value, id in
            #expect(action == .version && id == 41)
            choices.append(value)
        }
        defer { player.detach() }
        let panel = EpisodePanel(host: player, id: 41, trigger: .episodes)
        let versions: [EpisodeList.Version] = [
            .init(id: 45, title: "星海组", detail: "硬盘未连接", current: false, available: false),
            .init(id: 46, title: "星海组", detail: "1080p", current: true, available: true),
            .init(id: 47, title: "星海组", detail: "1080p", current: false, available: true),
        ]
        let list = EpisodeList(message: "", versions: versions, rows: episodes(3).rows)
        panel.update(PopoverState(id: 41, generation: 7, episodes: list, danmaku: nil))
        let popup = NSPopover()
        popup.contentViewController = panel
        player.popover = popup
        let button = panel.versions
        #expect(button.numberOfItems == 3)
        #expect(panel.tabTarget(from: panel.table, reverse: true) === button)
        #expect(panel.tabTarget(from: button, reverse: false) === panel.table)
        #expect(panel.tabTarget(from: panel.table, reverse: false) == nil)
        #expect(button.indexOfSelectedItem == 1)
        #expect(button.item(at: 0)?.isEnabled == false)
        button.selectItem(at: 2)
        button.sendAction(button.action, to: button.target)
        #expect(choices == [47])
        #expect(panel.view.bounds.contains(button.frame))
    }

    @Test func togglesAndSlidersStayInPlaceDuringSourceUpdates() throws {
        let parent = NSView(frame: NSRect(x: 0, y: 0, width: 900, height: 600))
        var actions: [Action] = []
        var values: [Int64] = []
        let player = host(parent, action: .danmaku) { action, value, id in
            #expect(id == 19)
            actions.append(action)
            values.append(value)
        }
        defer { player.detach() }
        let panel = DanmakuPanel(host: player, id: 19, trigger: .danmaku)
        func update(_ enabled: Bool, failure: String = "") {
            let data = DanmakuState(show: enabled, area: 50, scale: 100, opacity: 85, fixed: true, merge: false,
                                     title: "星海 第 1 集", detail: "弹弹play · 12 条", failure: failure,
                                     loading: false, online: true, refresh: true, manual: true, candidates: nil)
            panel.update(PopoverState(id: 19, generation: 7, episodes: nil, danmaku: data))
            panel.view.layoutSubtreeIfNeeded()
        }
        update(true)
        checkControls(panel)
        let popup = NSPopover()
        popup.contentViewController = panel
        popup.animates = false
        player.popover = popup
        let scale = try #require(panel.controls.first { $0.item == .danmakuScale } as? NSSlider)
        let area = try #require(panel.controls.first { $0.item == .danmakuArea } as? NSSegmentedControl)
        let show = try #require(panel.entry as? NSSwitch)
        #expect(area.selectedSegment == 1 && scale.doubleValue == 100)
        let settings = try #require(panel.tabTarget(from: show, reverse: false))
        #expect(settings.item == .danmakuSettings && settings.accessibilityLabel() == "弹幕设置…")
        #expect(panel.tabTarget(from: settings, reverse: false)?.item == .danmakuSearch)
        #expect(panel.tabTarget(from: area, reverse: false) === scale)
        let thumb = scale.knob
        let grip = NSPoint(x: thumb.midX + 2, y: thumb.midY)
        let middle = NSPoint(x: scale.travel.midX + 2, y: thumb.midY)
        #expect(scale.releaseValue(from: grip, thumb: thumb, to: middle) == 125)
        #expect(scale.releaseValue(from: grip, thumb: thumb, to: grip) == nil)
        #expect(scale.releaseValue(from: grip, thumb: thumb, to: NSPoint(x: -20, y: 0)) == 50)
        #expect(panel.keyDown(124, on: area))
        #expect(panel.keyDown(123, on: scale))
        #expect(panel.keyDown(49, on: show))
        #expect(actions == [.danmakuArea, .danmakuScale, .showDanmaku])
        #expect(values == [75, 95, 0])
        update(false, failure: "无法连接弹幕服务，请检查网络")
        checkControls(panel)
        #expect(!area.isEnabled && !scale.isEnabled && show.isEnabled)
        let restore = try #require(panel.controls.first { $0.item == .danmakuRestore })
        #expect(panel.tabTarget(from: restore, reverse: false) == nil)
        #expect(panel.controls.contains { $0 === scale })
        let refresh = try #require(panel.controls.first { $0.item == .danmakuRefresh } as? NSButton)
        #expect(refresh.title == "重试")
        #expect(panel.view.frame.height > 220 && panel.view.frame.height <= 408)
        player.closePopover()
        panel.emit(.danmakuRefresh)
        #expect(actions.count == 3)
    }

    @Test func candidateMenuAndDismissalBelongToOnePresentation() throws {
        let parent = NSView(frame: NSRect(x: 0, y: 0, width: 900, height: 600))
        var actions: [Action] = []
        var keys: [Int64] = []
        let player = host(parent, action: .danmaku) { action, value, id in
            #expect(id == 63)
            actions.append(action)
            keys.append(value)
        }
        defer { player.detach() }
        let panel = DanmakuPanel(host: player, id: 63, trigger: .danmaku)
        let data = DanmakuState(show: true, area: 75, scale: 100, opacity: 75, fixed: false, merge: true,
                                title: "未匹配到弹幕", detail: "", failure: "",
                                loading: false, online: true, refresh: true, manual: false,
                                candidates: [.init(key: 12, label: "星海 第 1 集 · 弹弹play"),
                                             .init(key: 16, label: "星海 第 1 集 · B 站")])
        panel.update(PopoverState(id: 63, generation: 7, episodes: nil, danmaku: data))
        let popup = NSPopover()
        popup.contentViewController = panel
        player.popover = popup
        checkControls(panel)
        let button = try #require(panel.controls.first { $0 is NSPopUpButton } as? NSPopUpButton)
        let settings = try #require(panel.tabTarget(from: panel.entry, reverse: false))
        #expect(settings.item == .danmakuSettings)
        #expect(panel.tabTarget(from: settings, reverse: false) === button)
        #expect(button.numberOfItems == 3)
        button.menu?.performActionForItem(at: 2)
        #expect(actions == [.danmakuCandidate] && keys == [16])
        let closing = Notification(name: NSPopover.willCloseNotification, object: popup)
        panel.popoverWillClose(closing)
        panel.popoverWillClose(closing)
        panel.emit(.danmakuRefresh)
        #expect(actions == [.danmakuCandidate, .dismiss])
        #expect(player.popover == nil && player.dismissed == 63)
    }
}
