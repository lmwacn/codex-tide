#import <AppKit/AppKit.h>
#import "panel.h"

typedef NS_ENUM(NSInteger, TideOrbStyle) { TideOrbRing, TideOrbPill, TideOrbText };

@interface TideOrb : NSButton
@property(nonatomic, readonly) TideOrbStyle style;
- (instancetype)initWithDefaults:(NSUserDefaults *)defaults;
- (void)setOrbStyle:(TideOrbStyle)style;
- (void)updateRemaining:(NSNumber *)percent;
- (void)restorePosition;
- (NSRectEdge)popoverEdge;
@end

@interface TideOrbPanel : NSPanel
- (instancetype)initWithOrb:(TideOrb *)orb;
@end

@interface QuotaPanelController (OrbActions)
- (void)orbMenu:(TideOrb *)orb;
- (void)orbWillMove:(TideOrb *)orb;
- (void)refresh:(NSButton *)sender;
@end
