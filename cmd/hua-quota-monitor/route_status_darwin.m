#import "route_status.h"
#import <QuartzCore/QuartzCore.h>

@implementation TideRouteStatus {
    NSButton *_button;
    NSString *_quota;
    NSString *_suffix;
    NSString *_idleTip;
    CALayer *_pulse;
    NSNumber *_active;
    NSUInteger _generation;
}

- (instancetype)initWithButton:(NSButton *)button {
    if ((self = [super init])) {
        _button = [button retain];
        _idleTip = [button.toolTip copy];
        button.wantsLayer = YES;
        _pulse = [[CALayer alloc] init];
        _pulse.frame = CGRectMake(5, 1, 5, 3);
        _pulse.cornerRadius = 1.5;
        _pulse.backgroundColor = NSColor.controlAccentColor.CGColor;
        _pulse.hidden = YES;
        [button.layer addSublayer:_pulse];
    }
    return self;
}

- (void)dealloc {
    [_pulse removeFromSuperlayer];
    [_pulse release];
    [_active release];
    [_idleTip release];
    [_quota release];
    [_suffix release];
    [_button release];
    [super dealloc];
}

- (void)display:(NSString *)suffix tip:(NSString *)tip {
    [_suffix release];
    _suffix = [suffix copy];
    _button.title = [_quota stringByAppendingString:suffix ?: @""];
    _button.toolTip = tip ?: _idleTip;
}

- (void)updateTitle:(NSString *)title routes:(NSArray *)routes {
    if (![_quota isEqual:title]) {
        [_quota release];
        _quota = [title copy];
        _button.title = [_quota stringByAppendingString:_suffix ?: @""];
    }
    NSDictionary *current = nil, *finished = nil;
    NSUInteger count = 0;
    for (NSDictionary *route in routes) {
        if ([route[@"status"] isEqual:@"处理中"] && [route[@"accounts"] count]) {
            if (!current) current = route;
            count++;
        } else if ([_active isEqual:route[@"id"]]) {
            finished = route;
        }
    }
    if (!current && !_active) return;
    NSDictionary *row = current ?: finished;
    NSString *name = [row[@"accounts"] lastObject];
    if (!current) {
        name = [name stringByReplacingOccurrencesOfString:@" [(][0-9]{3}[)]$" withString:@""
            options:NSRegularExpressionSearch range:NSMakeRange(0,name.length)];
    }
    // 顶栏只留短名，避免长名称挤掉其他菜单项。
    NSString *shortName = name;
    if (name.length > 8) {
        NSRange prefix = [name rangeOfComposedCharacterSequencesForRange:NSMakeRange(0,7)];
        shortName = [[name substringWithRange:prefix] stringByAppendingString:@"…"];
    }
    NSUInteger generation = ++_generation;
    [_active release];
    _active = [current[@"id"] retain];
    _pulse.hidden = current == nil;
    BOOL animate = current && !NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion;
    if (!animate) [_pulse removeAllAnimations];
    if (animate && ![_pulse animationForKey:@"transfer"]) {
        CABasicAnimation *move = [CABasicAnimation animationWithKeyPath:@"transform.translation.x"];
        move.fromValue = @0;
        move.toValue = @13;
        move.duration = 0.85;
        move.repeatCount = HUGE_VALF;
        [_pulse addAnimation:move forKey:@"transfer"];
    }
    if (!name.length) { [self display:nil tip:nil]; return; }
    NSInteger code = [row[@"code"] integerValue];
    BOOL ok = code >= 200 && code < 300 && ![row[@"status"] hasPrefix:@"已中断"];
    NSString *symbol = current ? @"→" : (ok ? @"✓" : @"!");
    NSString *extra = count > 1 ? [NSString stringWithFormat:@" +%lu",(unsigned long)count-1] : @"";
    [self display:[NSString stringWithFormat:@" %@ %@%@",symbol,shortName,extra]
              tip:[NSString stringWithFormat:@"%@ · %@ · %@",name,row[@"strategy"],row[@"status"]]];
    if (!current) {
        // 之前的完成提示不能清掉随后到达的请求。
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 1500 * NSEC_PER_MSEC),dispatch_get_main_queue(),^{
            if (generation == self->_generation) [self display:nil tip:nil];
        });
    }
}
@end
