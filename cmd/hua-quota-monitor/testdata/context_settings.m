// 在独立 AppKit 进程中验证实际控件和回调，不打开应用窗口。
#import "panel_darwin.m"

static NSString *action;
void quotaMenuAction(char *operation) { action = @(operation); }
NSMenu *quota_menu_for_entries(NSArray *items) { abort(); }

@interface TestPanel : QuotaPanelController
@property(copy) NSArray *entries;
@end
@implementation TestPanel
- (void)showMenu:(NSArray *)entries from:(NSView *)sender belowButton:(BOOL)below {
    assert(below);
    self.entries = entries;
}
@end

static NSControl *findControl(NSView *view, NSString *identifier) {
    if ([view.identifier isEqual:identifier]) return (id)view;
    for (NSView *child in view.subviews) {
        NSControl *result = findControl(child, identifier);
        if (result) return result;
    }
    return nil;
}

int main(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        TestPanel *panel = [[TestPanel alloc] initWithButton:nil];
        for (NSString *mode in @[@"smart", @"quota", @"expiry"]) {
            NSDictionary *reset = @{@"mode":mode, @"enabled":@NO, @"minutes":@60, @"threshold":@0,
                                    @"notify_after":@YES, @"notify_before":@NO, @"force":@NO};
            [panel updateModel:@{@"panel":@{@"reset":reset, @"source":@"local",
                                              @"settings":@[@{@"title":@"同步本地项目", @"action":@"sync"}]}}];
            NSView *home = [panel makeContent];
            assert(findControl(home, @"add-account"));
            NSView *settings = [panel makeSettings];
            assert(!!findControl(settings, @"reset-minutes") == ![mode isEqual:@"quota"]);
            assert(!!findControl(settings, @"reset-threshold") == ![mode isEqual:@"expiry"]);
            assert([(NSSwitch *)findControl(settings, @"reset-after") state] == NSControlStateValueOn);
            for (NSString *identifier in @[@"reset-enable", @"reset-before", @"reset-after", @"reset-force",
                                           @"reset-history", @"sync"]) {
                NSControl *item = findControl(settings, identifier);
                assert(item.enabled);
                [item sendAction:item.action to:item.target];
                assert([action isEqual:identifier]);
            }
        }
        NSDictionary *sync = @{@"title":@"添加备注", @"action":@"note:demo"};
        NSDictionary *manual = @{@"title":@"使用重置卡", @"action":@"reset-use:demo"};
        NSDictionary *account = @{@"label":@"示例", @"name":@"demo", @"actions":@[@{@"action":@"select:demo"}, sync, manual]};
        [panel updateModel:@{@"panel":@{@"source":@"local", @"accounts":@[account]}}];
        NSButton *more = [NSButton buttonWithTitle:@"•••" target:nil action:nil];
        more.identifier = @"demo";
        [panel more:more];
        assert([panel.entries isEqualToArray:(@[sync, manual])]);
        NSDictionary *switchable = @{@"label":@"乙", @"name":@"other", @"actions":@[
            @{@"title":@"切换登录", @"action":@"activate:other"},
            @{@"title":@"删除账号…", @"action":@"delete:other"}]};
        [panel updateModel:@{@"panel":@{@"accounts":@[switchable], @"switch_message":@"Codex 重连，保留当前窗口。"}}];
        NSButton *swap = (id)findControl([panel makeContent], @"activate:other");
        assert([swap.title isEqual:@"切换登录 ›"] && swap.enabled);
        NSButton *switchMore = [NSButton buttonWithTitle:@"•••" target:nil action:nil];
        switchMore.identifier = @"other";
        [panel more:switchMore];
        assert(panel.entries.count == 1 && [panel.entries[0][@"action"] isEqual:@"delete:other"]);
        NSArray *additions = @[@{@"title":@"导入账号", @"action":@"import"}];
        NSDictionary *snapshot = @{@"name":@"shared", @"label":@"同名", @"cached":@YES,
                                   @"note":@"工作区 A", @"actions":@[@{@"title":@"编辑备注", @"action":@"note:shared"}]};
        NSArray *accounts = @[account, snapshot, @{@"name":@"b",@"label":@"同名"}, @{@"name":@"c",@"label":@"丙"}, @{@"name":@"d",@"label":@"丁"}];
        [panel updateModel:@{@"panel":@{@"source":@"local", @"additions":additions,
                                         @"accounts":accounts, @"reset":@{@"mode":@"expiry"}}}];
        NSView *home = [panel makeContent];
        NSButton *add = (id)findControl(home, @"add-account");
        assert([add.title isEqual:@"添加账号"]);
        [add sendAction:add.action to:add.target];
        assert([panel.entries isEqualToArray:additions]);
        NSView *shared = (NSView *)findControl(home, @"shared");
        assert([shared.accessibilityLabel containsString:@"缓存 · 工作区 A"]);
        NSSearchField *search = [panel valueForKey:@"search"];
        search.stringValue = @"工作区";
        [panel controlTextDidChange:[NSNotification notificationWithName:NSControlTextDidChangeNotification object:search]];
        assert(!shared.hidden && findControl(home, @"b").hidden);
        NSView *settings = [panel makeSettings];
        assert(findControl(settings, @"reset-enable").enabled);
        assert(!findControl(settings, @"source:magpie") && !findControl(settings, @"source:local"));
        [panel release];
    }
    return 0;
}
