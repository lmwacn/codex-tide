#import <AppKit/AppKit.h>

@interface TideRouteStatus : NSObject
- (instancetype)initWithButton:(NSButton *)button;
- (void)updateTitle:(NSString *)title routes:(NSArray *)routes;
@end
