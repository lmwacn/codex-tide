#import "panel_darwin.m"

void quotaMenuAction(char *operation) { abort(); }
NSMenu *quota_menu_for_entries(NSArray *items) { abort(); }

@interface RouteTestApp : NSApplication
@end
@implementation RouteTestApp
- (void)activateIgnoringOtherApps:(BOOL)flag {}
@end

static NSButton *findButton(NSView *root, SEL action, NSString *identifier) {
    for (NSView *view in root.subviews) {
        if ([view isKindOfClass:NSButton.class] && ((NSButton *)view).action == action &&
            (!identifier || [identifier isEqual:view.identifier])) return (NSButton *)view;
        NSButton *child = findButton(view, action, identifier);
        if (child) return child;
    }
    return nil;
}

static NSDictionary *snapshot(int n) {
    NSMutableArray *rows = [NSMutableArray array];
    for (int i = n; i > 0; --i) {
        [rows addObject:@{@"id":@(i), @"status":@"处理中", @"time":@"12:00:00",
            @"accounts":@[@"测试账号"], @"model":@"模型", @"strategy":@"自动分配"}];
    }
    return @{@"panel":@{@"routes":rows}};
}

int main(void) {
    @autoreleasepool {
        [RouteTestApp sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
        QuotaPanelController *panel = [[QuotaPanelController alloc] initWithButton:nil];
        [panel updateModel:snapshot(24)];
        NSView *routes = [panel makeRoutes];
        assert(!findButton(routes,@selector(toggleRoute:),nil));
        NSButton *all = findButton(routes,@selector(openHistory:),nil);
        assert(all && [all sendAction:all.action to:all.target]);
        NSWindow *window = [panel valueForKey:@"historyWindow"];
        assert(window.visible && !NSApp.modalWindow && !window.parentWindow);
        NSScrollView *scroll = window.contentView.subviews.firstObject;
        NSButton *item = findButton(scroll.documentView,@selector(toggleRoute:),@"20");
        assert(item && NSHeight(scroll.documentView.frame)>NSHeight(scroll.frame));
        [scroll.contentView scrollToPoint:NSMakePoint(0,NSMinY(item.frame)+1)];
        CGFloat initial = NSHeight(scroll.documentView.frame);
        assert([item sendAction:item.action to:item.target]);
        assert(NSHeight(scroll.documentView.frame)>initial);
        [panel popoverDidClose:nil];
        [panel updateModel:snapshot(25)];
        assert(window.visible && findButton(scroll.documentView,@selector(toggleRoute:),@"25"));
        assert([[panel valueForKey:@"expandedRoute"] integerValue] == 20);
        item = findButton(scroll.documentView,@selector(toggleRoute:),@"20");
        assert(fabs(NSMinY(item.frame)+1-NSMinY(scroll.contentView.bounds)) < 1);
        [window setContentSize:NSMakeSize(490,300)];
        [window close];
        assert(!window.visible);
        [panel updateModel:snapshot(0)];
        [panel showRoutes];
        assert(window.visible && [panel valueForKey:@"historyWindow"] == window);
        assert(!findButton(scroll.documentView,@selector(toggleRoute:),nil));
        [panel release];
    }
    return 0;
}
