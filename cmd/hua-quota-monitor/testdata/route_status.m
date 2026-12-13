#import "route_status_darwin.m"

int main(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        NSButton *button = [[[NSButton alloc] initWithFrame:NSMakeRect(0,0,140,24)] autorelease];
        TideRouteStatus *status = [[TideRouteStatus alloc] initWithButton:button];
        NSDictionary *a = @{@"id":@1,@"status":@"处理中",@"accounts":@[@"甲"],@"strategy":@"自动分配"};
        NSDictionary *b = @{@"id":@2,@"status":@"处理中",@"accounts":@[@"甲 (401)",@"乙"]};
        NSDictionary *done = @{@"id":@1,@"status":@"HTTP 200",@"code":@200,@"accounts":@[@"甲 (200)"]};
        [status updateTitle:@"47%" routes:@[done]];
        assert([button.title isEqual:@"47%"]);
        [status updateTitle:@"47%" routes:@[a]];
        assert([button.title isEqual:@"47% → 甲"]);
        [status updateTitle:@"46%" routes:@[b,a]];
        assert([button.title isEqual:@"46% → 乙 +1"]);
        [status updateTitle:@"46%" routes:@[a]];
        [status updateTitle:@"46%" routes:@[done]];
        assert([button.title isEqual:@"46% ✓ 甲"]);
        [status updateTitle:@"45%" routes:@[b]];
        [NSRunLoop.mainRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:1.65]];
        assert([button.title isEqual:@"45% → 乙"]);
        [status updateTitle:@"45%" routes:@[@{@"id":@2,@"status":@"已中断",@"code":@200,@"accounts":@[@"乙 (200)"]}]];
        assert([button.title isEqual:@"45% ! 乙"]);
        [status updateTitle:@"44%" routes:@[]];
        [NSRunLoop.mainRunLoop runUntilDate:[NSDate dateWithTimeIntervalSinceNow:1.65]];
        assert([button.title isEqual:@"44%"]);
        [status release];
    }
}
