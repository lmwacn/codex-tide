#import "floating.h"

static NSString *const OrbPosition = @"TideOrbOrigin";
static NSString *const OrbStyleKey = @"TideOrbStyle";

@implementation TideOrbPanel
- (instancetype)initWithOrb:(TideOrb *)orb {
    self = [super initWithContentRect:orb.bounds
        styleMask:NSWindowStyleMaskNonactivatingPanel | NSWindowStyleMaskBorderless
        backing:NSBackingStoreBuffered defer:NO];
    if (!self) return nil;
    self.opaque = NO;
    self.backgroundColor = NSColor.clearColor;
    self.hasShadow = YES;
    self.level = NSFloatingWindowLevel;
    self.hidesOnDeactivate = NO;
    self.releasedWhenClosed = NO;
    self.excludedFromWindowsMenu = YES;
    // 不作为全屏辅助窗口，避免覆盖其他应用的原生全屏空间。
    self.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces |
        NSWindowCollectionBehaviorFullScreenNone | NSWindowCollectionBehaviorIgnoresCycle;
    self.contentView = orb;
    self.alphaValue = 0.82;
    [orb restorePosition];
    return self;
}
@end

static NSScreen *orbScreen(NSPoint point) {
    for (NSScreen *screen in NSScreen.screens)
        if (NSPointInRect(point, screen.frame)) return screen;
    return NSScreen.mainScreen ?: NSScreen.screens.firstObject;
}

static NSPoint orbSnap(NSRect frame, NSRect area) {
    area = NSInsetRect(area, 8, 8);
    CGFloat x0 = NSMinX(area), x1 = NSMaxX(area)-NSWidth(frame);
    CGFloat y0 = NSMinY(area), y1 = NSMaxY(area)-NSHeight(frame);
    CGFloat x = MAX(x0,MIN(x1,frame.origin.x)), y = MAX(y0,MIN(y1,frame.origin.y));
    if (MIN(x-x0,x1-x) <= MIN(y-y0,y1-y)) x = x-x0 < x1-x ? x0 : x1;
    else y = y-y0 < y1-y ? y0 : y1;
    return NSMakePoint(round(x),round(y));
}

@implementation TideOrb {
    NSUserDefaults *_defaults;
    NSTrackingArea *_tracking;
    NSInteger _remaining;
    NSPoint _down, _origin;
    BOOL _dragging;
}

- (instancetype)initWithDefaults:(NSUserDefaults *)defaults {
    self = [super initWithFrame:NSMakeRect(0,0,52,52)];
    if (!self) return nil;
    _defaults = [defaults retain];
    _style = [defaults integerForKey:OrbStyleKey];
    if (_style < TideOrbRing || _style > TideOrbText) _style = TideOrbRing;
    self.bordered = NO;
    self.title = @"";
    self.appearance = [NSAppearance appearanceNamed:NSAppearanceNameAqua];
    [self setFrameSize:[self orbSize]];
    [self updateRemaining:nil];
    [NSNotificationCenter.defaultCenter addObserver:self selector:@selector(screenChanged:)
        name:NSApplicationDidChangeScreenParametersNotification object:nil];
    return self;
}

- (void)dealloc {
    [NSNotificationCenter.defaultCenter removeObserver:self];
    [_tracking release];
    [_defaults release];
    [super dealloc];
}

- (NSSize)orbSize {
    if (_style == TideOrbPill) return NSMakeSize(92,36);
    if (_style == TideOrbText) return NSMakeSize(56,30);
    return NSMakeSize(52,52);
}

- (void)setOrbStyle:(TideOrbStyle)style {
    if (style < TideOrbRing || style > TideOrbText) return;
    _style = style;
    [_defaults setInteger:style forKey:OrbStyleKey];
    if (self.window) {
        [self.window setContentSize:[self orbSize]];
        [self restorePosition];
        [self.window invalidateShadow];
    } else [self setFrameSize:[self orbSize]];
    self.needsDisplay = YES;
}

- (void)screenChanged:(NSNotification *)notification {
    if (!_dragging) [self restorePosition];
}

- (void)restorePosition {
    if (!self.window) return;
    NSRect frame = self.window.frame;
    NSString *position = [_defaults stringForKey:OrbPosition];
    if (position.length) frame.origin = NSPointFromString(position);
    else {
        NSRect area = NSScreen.mainScreen.visibleFrame;
        frame.origin = NSMakePoint(NSMaxX(area)-NSWidth(frame),NSMidY(area)-NSHeight(frame)/2);
    }
    NSScreen *screen = orbScreen(NSMakePoint(NSMidX(frame),NSMidY(frame)));
    if (screen) [self.window setFrameOrigin:orbSnap(frame,screen.visibleFrame)];
}

- (NSRectEdge)popoverEdge {
    NSRect frame = self.window.frame, area = self.window.screen.visibleFrame;
    CGFloat left = NSMinX(frame)-NSMinX(area), right = NSMaxX(area)-NSMaxX(frame);
    CGFloat bottom = NSMinY(frame)-NSMinY(area), top = NSMaxY(area)-NSMaxY(frame);
    if (MAX(left,right) >= 390 && (MIN(left,right) <= MIN(top,bottom) || MAX(top,bottom) < 540))
        return left > right ? NSRectEdgeMinX : NSRectEdgeMaxX;
    return NSMidY(frame) < NSMidY(area) ? NSRectEdgeMaxY : NSRectEdgeMinY;
}

- (NSString *)caption {
    return _remaining < 0 ? @"—" : [NSString stringWithFormat:@"%ld%%",(long)_remaining];
}

- (void)updateRemaining:(NSNumber *)percent {
    _remaining = [percent isKindOfClass:NSNumber.class] && percent.integerValue >= 0 &&
        percent.integerValue <= 100 ? percent.integerValue : -1;
    self.accessibilityLabel = _remaining < 0 ? @"Tide，暂无额度" :
        [@"Tide，剩余额度 " stringByAppendingString:[self caption]];
    self.toolTip = @"单击查看账号，双击刷新，拖动调整位置，右键打开菜单";
    self.needsDisplay = YES;
}

- (BOOL)isOpaque { return NO; }
- (BOOL)isFlipped { return NO; }

- (void)drawRect:(NSRect)dirtyRect {
    NSRect b = self.bounds;
    CGFloat r = NSHeight(b)/2;
    NSBezierPath *surface = [NSBezierPath bezierPathWithRoundedRect:NSInsetRect(b,.5,.5) xRadius:r yRadius:r];
    [NSColor.whiteColor setFill];
    [surface fill];
    [[NSColor colorWithWhite:0 alpha:.09] setStroke];
    [surface stroke];
    NSColor *color = _remaining < 0 ? NSColor.systemGrayColor : _remaining <= 10 ?
        NSColor.systemRedColor : _remaining <= 25 ? NSColor.systemOrangeColor : NSColor.systemGreenColor;
    if (_style != TideOrbText) {
        NSPoint center = NSMakePoint(r,r);
        CGFloat radius = r-5;
        NSBezierPath *track = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(5,5,2*radius,2*radius)];
        track.lineWidth = 3.5;
        [_remaining <= 0 ? [color colorWithAlphaComponent:.32] : [NSColor colorWithWhite:.92 alpha:1] setStroke];
        [track stroke];
        if (_remaining > 0) {
            NSBezierPath *arc = [NSBezierPath bezierPath];
            arc.lineWidth = track.lineWidth;
            arc.lineCapStyle = NSLineCapStyleRound;
            [arc appendBezierPathWithArcWithCenter:center radius:radius startAngle:90
                endAngle:90-3.6*_remaining clockwise:YES];
            [color setStroke];
            [arc stroke];
        }
    }
    NSString *caption = [self caption];
    CGFloat size = (_style == TideOrbRing && _remaining == 100) ? 12 : 14;
    NSColor *ink = _remaining <= 10 ? color : NSColor.labelColor;
    NSDictionary *attrs = @{NSFontAttributeName:[NSFont monospacedDigitSystemFontOfSize:size weight:NSFontWeightSemibold],
                            NSForegroundColorAttributeName:ink};
    NSSize textSize = [caption sizeWithAttributes:attrs];
    CGFloat x = _style == TideOrbPill ? 61 : NSMidX(b);
    [caption drawAtPoint:NSMakePoint(round(x-textSize.width/2),round(r-textSize.height/2)) withAttributes:attrs];
}

- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    if (_tracking) { [self removeTrackingArea:_tracking]; [_tracking release]; }
    _tracking = [[NSTrackingArea alloc] initWithRect:NSZeroRect options:NSTrackingActiveAlways |
        NSTrackingInVisibleRect | NSTrackingMouseEnteredAndExited owner:self userInfo:nil];
    [self addTrackingArea:_tracking];
}

- (void)setOpacity:(CGFloat)opacity {
    if (NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion) self.window.alphaValue = opacity;
    else [NSAnimationContext runAnimationGroup:^(NSAnimationContext *ctx) {
        ctx.duration = .15;
        self.window.animator.alphaValue = opacity;
    } completionHandler:nil];
}

- (void)mouseEntered:(NSEvent *)event { [self setOpacity:1]; }
- (void)mouseExited:(NSEvent *)event { if (!_dragging) [self setOpacity:.82]; }
- (BOOL)acceptsFirstMouse:(NSEvent *)event { return YES; }
- (void)rightMouseDown:(NSEvent *)event {
    [NSObject cancelPreviousPerformRequestsWithTarget:self];
    [self.target orbMenu:self];
}
- (void)mouseDown:(NSEvent *)event {
    [NSObject cancelPreviousPerformRequestsWithTarget:self];
    _down = NSEvent.mouseLocation;
    _origin = self.window.frame.origin;
    _dragging = NO;
}
- (void)mouseDragged:(NSEvent *)event {
    NSPoint p = NSEvent.mouseLocation;
    CGFloat dx = p.x-_down.x, dy = p.y-_down.y;
    if (!_dragging) {
        if (hypot(dx,dy)<4) return;
        _dragging = YES;
        [self.target orbWillMove:self];
    }
    [self.window setFrameOrigin:NSMakePoint(_origin.x+dx,_origin.y+dy)];
}
- (void)singleClick {
    if (self.window.visible) [self sendAction:self.action to:self.target];
}
- (void)mouseUp:(NSEvent *)event {
    if (_dragging) {
        _dragging = NO;
        NSRect frame = self.window.frame;
        NSScreen *screen = orbScreen(NSEvent.mouseLocation);
        frame.origin = orbSnap(frame,screen.visibleFrame);
        [_defaults setObject:NSStringFromPoint(frame.origin) forKey:OrbPosition];
        [self.window setFrame:frame display:YES animate:!NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion];
        [self setOpacity:NSPointInRect(NSEvent.mouseLocation,frame) ? 1 : .82];
    } else if (event.clickCount >= 2) {
        [self.target refresh:self];
    } else {
        [self performSelector:@selector(singleClick) withObject:nil afterDelay:NSEvent.doubleClickInterval];
    }
}
@end
