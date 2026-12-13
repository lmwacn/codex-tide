// 使用独立偏好域、离屏窗口与本地事件，不改变真实桌面。
#import "panel_darwin.m"

static NSString *action;
void quotaMenuAction(char *operation) { action = @(operation); }
NSMenu *quota_menu_for_entries(NSArray *items) { abort(); }

@interface OrbTestPanel : QuotaPanelController
@property BOOL opened, enabled;
@end

@implementation OrbTestPanel
- (void)setOrbVisible:(BOOL)visible { self.enabled = visible; }
- (void)showPanel { self.opened = YES; }
@end

static NSControl *findItem(NSView *view, NSString *name) {
    if ([view.identifier isEqual:name]) return (id)view;
    for (NSView *child in view.subviews) {
        NSControl *item = findItem(child,name);
        if (item) return item;
    }
    return nil;
}

int main(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        NSString *suite = NSUUID.UUID.UUIDString;
        NSUserDefaults *prefs = [[NSUserDefaults alloc] initWithSuiteName:suite];
        OrbTestPanel *panel = [[OrbTestPanel alloc] initWithButton:nil defaults:prefs];
        [panel updateModel:@{@"panel":@{},@"title":@"20% · 30 点", @"remaining":@20}];
        NSView *settings = [panel makeSettings];
        NSSwitch *toggle = (id)findItem(settings,@"orb-enabled");
        assert(toggle && toggle.state == NSControlStateValueOff && !findItem(settings,@"orb-style"));
        toggle.state = NSControlStateValueOn;
        [toggle sendAction:toggle.action to:toggle.target];
        assert(panel.enabled && [prefs boolForKey:@"TideOrbEnabled"]);
        TideOrb *orb = [panel valueForKey:@"orb"];
        assert([orb.accessibilityLabel containsString:@"20%"]);
        [panel updateModel:@{@"panel":@{}}];
        assert([orb.accessibilityLabel containsString:@"暂无额度"]);
        [prefs setObject:@"{999999, 999999}" forKey:@"TideOrbOrigin"];
        TideOrbPanel *window = [[TideOrbPanel alloc] initWithOrb:orb];
        assert(!window.visible && NSEqualSizes(window.frame.size,NSMakeSize(52,52)));
        NSRect area = NSScreen.mainScreen.visibleFrame;
        assert(NSContainsRect(area,window.frame));
        assert(orb.popoverEdge == NSRectEdgeMinX);
        NSSegmentedControl *style = (id)findItem([panel makeSettings],@"orb-style");
        assert(style && style.segmentCount == 3);
        for (NSInteger i = 0; i < 3; ++i) {
            style.selectedSegment = i;
            [style sendAction:style.action to:style.target];
            TideOrb *restored = [[TideOrb alloc] initWithDefaults:prefs];
            assert(restored.style == i && NSEqualSizes(restored.bounds.size,orb.bounds.size));
            [restored release];
            for (NSNumber *percent in @[@0,@10,@11,@25,@26,@100]) {
                [orb updateRemaining:percent];
                NSBitmapImageRep *bitmap = [orb bitmapImageRepForCachingDisplayInRect:orb.bounds];
                [orb cacheDisplayInRect:orb.bounds toBitmapImageRep:bitmap];
                assert(bitmap.pixelsWide && bitmap.pixelsHigh);
            }
        }
        [orb sendAction:orb.action to:orb.target];
        assert(panel.opened && [panel valueForKey:@"anchor"] == orb);
        NSEvent *doubleClick = [NSEvent mouseEventWithType:NSEventTypeLeftMouseUp location:NSZeroPoint
            modifierFlags:0 timestamp:0 windowNumber:0 context:nil eventNumber:0 clickCount:2 pressure:0];
        [orb mouseUp:doubleClick];
        assert([action isEqual:@"refresh"]);
        toggle.state = NSControlStateValueOff;
        [toggle sendAction:toggle.action to:toggle.target];
        assert(!panel.enabled && ![prefs boolForKey:@"TideOrbEnabled"]);
        [window release];
        [panel release];
        [prefs removePersistentDomainForName:suite];
        [prefs release];
    }
    return 0;
}
