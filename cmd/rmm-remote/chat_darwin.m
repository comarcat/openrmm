//go:build darwin && cgo

#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>
#import <CoreGraphics/CoreGraphics.h>
extern void rmmChatSend(char *text);
extern void rmmApprovalDecided(int decision);
// How the window names the person here and the technician.
static NSString *selfLabel;
static NSString *techLabel;
static NSImage *customBrandLogo;

@interface RMMChatController : NSObject <NSWindowDelegate>
@property(strong) NSWindow *window;
@property(strong) NSTextView *history;
@property(strong) NSTextField *input;
- (instancetype)initWithTitle:(NSString *)title logo:(NSImage *)logo;
- (void)send:(id)sender;
- (void)append:(NSString *)text role:(int)role;
@end

@implementation RMMChatController
- (instancetype)initWithTitle:(NSString *)title logo:(NSImage *)logo {
    self = [super init];
    if (!self) return nil;
    NSString *winTitle = (title && title.length) ? title : @"OpenRMM — Chat with technician";
    self.window = [[[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 440, 396)
        styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable
        backing:NSBackingStoreBuffered defer:NO] autorelease];
    self.window.title = winTitle;
    self.window.delegate = self;
    self.window.releasedWhenClosed = NO;
    NSView *content = self.window.contentView;

    // Compact header bar displaying the company logo (or OpenRMM default) and chat title.
    NSView *header = [[[NSView alloc] initWithFrame:NSMakeRect(0, 360, 440, 36)] autorelease];
    header.autoresizingMask = NSViewWidthSizable | NSViewMinYMargin;
    header.wantsLayer = YES;
    header.layer.backgroundColor = [NSColor colorWithSRGBRed:0.10 green:0.10 blue:0.11 alpha:1].CGColor;
    NSImage *headerImg = logo ? logo : [NSApp applicationIconImage];
    if (headerImg) {
        NSImageView *iconView = [[[NSImageView alloc] initWithFrame:NSMakeRect(12, 6, 24, 24)] autorelease];
        iconView.image = headerImg;
        iconView.imageScaling = NSImageScaleProportionallyUpOrDown;
        [header addSubview:iconView];
    }
    NSTextField *headerTitle = [[[NSTextField alloc] initWithFrame:NSMakeRect(headerImg ? 44 : 12, 8, 384, 20)] autorelease];
    headerTitle.stringValue = winTitle;
    headerTitle.editable = NO;
    headerTitle.selectable = NO;
    headerTitle.bordered = NO;
    headerTitle.drawsBackground = NO;
    headerTitle.textColor = [NSColor colorWithSRGBRed:0.92 green:0.92 blue:0.94 alpha:1];
    headerTitle.font = [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold];
    headerTitle.autoresizingMask = NSViewWidthSizable;
    [header addSubview:headerTitle];
    [content addSubview:header];

    NSScrollView *scroll = [[[NSScrollView alloc] initWithFrame:NSMakeRect(12, 54, 416, 298)] autorelease];
    scroll.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    scroll.hasVerticalScroller = YES;
    self.history = [[[NSTextView alloc] initWithFrame:scroll.contentView.bounds] autorelease];
    self.history.editable = NO;
    self.history.selectable = YES;
    self.history.richText = YES;
    self.history.verticallyResizable = YES;
    self.history.autoresizingMask = NSViewWidthSizable;
    self.history.textContainer.widthTracksTextView = YES;
    self.history.backgroundColor = [NSColor colorWithSRGBRed:0.10 green:0.10 blue:0.10 alpha:1];
    scroll.documentView = self.history;
    [content addSubview:scroll];
    self.input = [[[NSTextField alloc] initWithFrame:NSMakeRect(12, 12, 328, 30)] autorelease];
    self.input.autoresizingMask = NSViewWidthSizable;
    self.input.placeholderString = @"Type a message…";
    self.input.target = self;
    self.input.action = @selector(send:);
    [content addSubview:self.input];
    NSButton *button = [[[NSButton alloc] initWithFrame:NSMakeRect(348, 10, 80, 34)] autorelease];
    button.title = @"Send";
    button.bezelStyle = NSBezelStyleRounded;
    button.autoresizingMask = NSViewMinXMargin;
    button.target = self;
    button.action = @selector(send:);
    [content addSubview:button];
    [self.window center];
    [self.window orderFront:nil]; // do not steal focus from the remote desktop
    return self;
}
- (void)dealloc { self.window.delegate = nil; [_window release]; [_history release]; [_input release]; [super dealloc]; }
- (BOOL)windowShouldClose:(NSWindow *)sender { [sender orderOut:nil]; return NO; }
- (void)send:(id)sender {
    NSString *text = [self.input.stringValue stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet];
    if (!text.length) return;
    rmmChatSend((char *)text.UTF8String); // Go copies before returning
    [self append:text role:0];
    self.input.stringValue = @"";
}
// role: 0 the person here (selfLabel), 1 the technician (techLabel), 2 a guest, whose text
// already starts with their label (chatLine in chat.go).
- (void)append:(NSString *)text role:(int)role {
    NSColor *color = role == 1 ? [NSColor colorWithSRGBRed:0.85 green:0.71 blue:1 alpha:1]
                   : role == 2 ? [NSColor colorWithSRGBRed:0.96 green:0.76 blue:0.42 alpha:1]
                               : [NSColor colorWithSRGBRed:0.64 green:0.91 blue:0.71 alpha:1];
    NSString *sender = role == 1 ? (techLabel ? techLabel : @"Technician") : (selfLabel ? selfLabel : @"You");
    NSString *line = role == 2 ? [NSString stringWithFormat:@"%@\n", text]
                   : [NSString stringWithFormat:@"%@: %@\n", sender, text];
    NSDictionary *attributes = @{NSForegroundColorAttributeName:color, NSFontAttributeName:[NSFont systemFontOfSize:13]};
    [self.history.textStorage appendAttributedString:[[[NSAttributedString alloc] initWithString:line attributes:attributes] autorelease]];
    [self.history scrollRangeToVisible:NSMakeRange(self.history.string.length, 0)];
    [self.window orderFront:nil];
}
@end

@interface RMMApprovalController : NSObject <NSWindowDelegate>
@property(strong) NSWindow *window;
@property(strong) NSTextField *countdownLabel;
@property(strong) NSTimer *timer;
@property(strong) NSDate *deadline;
@property(assign) BOOL finished;
- (instancetype)initWithTitle:(NSString *)title message:(NSString *)message logo:(NSImage *)logo timeoutSec:(int)timeoutSec;
- (void)finishWithCode:(int)code;
@end

static RMMApprovalController *approvalController;

@implementation RMMApprovalController
- (instancetype)initWithTitle:(NSString *)title message:(NSString *)message logo:(NSImage *)logo timeoutSec:(int)timeoutSec {
    self = [super init];
    if (!self) return nil;
    NSInteger sec = timeoutSec > 0 ? timeoutSec : 600;
    self.deadline = [NSDate dateWithTimeIntervalSinceNow:(NSTimeInterval)sec];
    self.window = [[[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 420, 176)
        styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable
        backing:NSBackingStoreBuffered defer:NO] autorelease];
    self.window.title = (title && title.length) ? title : @"Remote access request";
    self.window.level = NSFloatingWindowLevel;
    self.window.delegate = self;
    self.window.releasedWhenClosed = NO;
    if (@available(macOS 10.14, *)) {
        self.window.appearance = [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
    }
    NSView *content = self.window.contentView;
    NSImage *img = logo ? logo : [NSApp applicationIconImage];
    if (img) {
        NSImageView *iconView = [[[NSImageView alloc] initWithFrame:NSMakeRect(18, 108, 40, 40)] autorelease];
        iconView.image = img;
        iconView.imageScaling = NSImageScaleProportionallyUpOrDown;
        [content addSubview:iconView];
    }
    NSTextField *msgLabel = [[[NSTextField alloc] initWithFrame:NSMakeRect(70, 96, 332, 54)] autorelease];
    msgLabel.stringValue = message ? message : @"A technician is requesting remote desktop access to this computer.";
    msgLabel.editable = NO;
    msgLabel.selectable = NO;
    msgLabel.bordered = NO;
    msgLabel.drawsBackground = NO;
    msgLabel.lineBreakMode = NSLineBreakByWordWrapping;
    msgLabel.usesSingleLineMode = NO;
    msgLabel.font = [NSFont systemFontOfSize:13 weight:NSFontWeightMedium];
    [content addSubview:msgLabel];

    self.countdownLabel = [[[NSTextField alloc] initWithFrame:NSMakeRect(70, 66, 332, 20)] autorelease];
    self.countdownLabel.editable = NO;
    self.countdownLabel.selectable = NO;
    self.countdownLabel.bordered = NO;
    self.countdownLabel.drawsBackground = NO;
    self.countdownLabel.textColor = [NSColor secondaryLabelColor];
    self.countdownLabel.font = [NSFont systemFontOfSize:12];
    [self updateCountdownText];
    [content addSubview:self.countdownLabel];

    NSButton *allowBtn = [[[NSButton alloc] initWithFrame:NSMakeRect(220, 16, 88, 32)] autorelease];
    allowBtn.title = @"Allow";
    allowBtn.bezelStyle = NSBezelStyleRounded;
    allowBtn.target = self;
    allowBtn.action = @selector(onAllow:);
    // Deliberately no Return keyEquivalent so accidental Enter never grants access.
    [content addSubview:allowBtn];

    NSButton *denyBtn = [[[NSButton alloc] initWithFrame:NSMakeRect(316, 16, 88, 32)] autorelease];
    denyBtn.title = @"Deny";
    denyBtn.bezelStyle = NSBezelStyleRounded;
    denyBtn.keyEquivalent = @"\033"; // Escape denies
    denyBtn.target = self;
    denyBtn.action = @selector(onDeny:);
    [content addSubview:denyBtn];

    [self.window center];
    [NSApp activateIgnoringOtherApps:YES];
    [self.window makeKeyAndOrderFront:nil];
    [self.window makeFirstResponder:denyBtn];

    self.timer = [NSTimer scheduledTimerWithTimeInterval:1.0 target:self selector:@selector(onTick:) userInfo:nil repeats:YES];
    return self;
}
- (NSInteger)remainingSeconds {
    NSTimeInterval rem = self.deadline ? [self.deadline timeIntervalSinceNow] : 0;
    if (rem <= 0) return 0;
    return (NSInteger)ceil(rem);
}
- (void)updateCountdownText {
    NSInteger s = [self remainingSeconds];
    self.countdownLabel.stringValue = [NSString stringWithFormat:@"Auto-denies in %ld:%02ld", (long)(s / 60), (long)(s % 60)];
}
- (void)onTick:(NSTimer *)t {
    if (self.finished) return;
    if ([self remainingSeconds] <= 0) {
        [self finishWithCode:3]; // timeout
        return;
    }
    [self updateCountdownText];
}
- (void)onAllow:(id)sender { [self finishWithCode:1]; }
- (void)onDeny:(id)sender { [self finishWithCode:2]; }
- (BOOL)windowShouldClose:(NSWindow *)sender { [self finishWithCode:2]; return NO; }
- (void)finishWithCode:(int)code {
    if (self.finished) return;
    self.finished = YES;
    [self.timer invalidate];
    self.timer = nil;
    [self.window orderOut:nil];
    rmmApprovalDecided(code);
    if (approvalController == self) {
        RMMApprovalController *old = approvalController;
        approvalController = nil;
        // Release after current AppKit event unwinds so sender/window stay valid.
        dispatch_async(dispatch_get_main_queue(), ^{
            [old release];
        });
    }
}
- (void)dealloc {
    [self.timer invalidate];
    self.window.delegate = nil;
    [_timer release];
    [_deadline release];
    [_countdownLabel release];
    [_window release];
    [super dealloc];
}
@end

static RMMChatController *chat;
static NSWindow *sessionBannerWindow;
static NSAlert *permissionAlert;

// TCC request functions can be called from any thread, but a LaunchAgent's
// consent sheet is only reliable when the request originates on the AppKit main
// thread that owns the host UI.
int rmmRequestScreenCapture(void) {
    __block BOOL allowed = NO;
    void (^request)(void) = ^{
        allowed = CGPreflightScreenCaptureAccess() || CGRequestScreenCaptureAccess();
    };
    if ([NSThread isMainThread]) request();
    else dispatch_sync(dispatch_get_main_queue(), request);
    return allowed ? 1 : 0;
}

// Either grant lets CGEventPost reach the HID tap: Accessibility, which is what
// Privacy & Security ▸ Accessibility lists and what adding the app there by
// hand gives, or the narrower "post events" one.
int rmmInputTrusted(void) {
    return (AXIsProcessTrusted() || CGPreflightPostEventAccess()) ? 1 : 0;
}

// Asks through Accessibility, not CGRequestPostEventAccess. On macOS 15.8 the
// latter puts its consent sheet up, but the app never appears in the
// Accessibility list the sheet sends the person to, so there was nothing to
// switch on and the app had to be added by hand. AXIsProcessTrustedWithOptions
// with the prompt option adds the app to that list (switched off) and shows
// the same kind of sheet. Only one of the two is asked: macOS drops a second
// prompt while the first is on screen.
int rmmRequestPostEvents(void) {
    __block BOOL allowed = NO;
    void (^request)(void) = ^{
        if (rmmInputTrusted()) {
            allowed = YES;
            return;
        }
        NSDictionary *options = @{(id)kAXTrustedCheckOptionPrompt: @YES};
        allowed = AXIsProcessTrustedWithOptions((CFDictionaryRef)options);
    };
    if ([NSThread isMainThread]) request();
    else dispatch_sync(dispatch_get_main_queue(), request);
    return allowed ? 1 : 0;
}

static void rmmOpenPrivacyPane(NSString *pane) {
    NSString *value = [NSString stringWithFormat:@"x-apple.systempreferences:com.apple.preference.security?%@", pane];
    [[NSWorkspace sharedWorkspace] openURL:[NSURL URLWithString:value]];
}

// macOS normally presents its own consent sheet on the first request. It does
// not promise to present it again after a denial, so follow up with an OpenRMM
// alert that tells the person at the Mac what is missing and opens the exact
// Privacy & Security pane. Recheck first in case the native sheet was accepted.
void rmmPermissionNotice(int screenAllowed, int accessibilityAllowed) {
    if (screenAllowed && accessibilityAllowed) return;
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 2 * NSEC_PER_SEC), dispatch_get_main_queue(), ^{
        BOOL screenMissing = !CGPreflightScreenCaptureAccess();
        // The caller says "allowed" also while the Accessibility request is
        // still to come: macOS takes one prompt at a time, and until the sidecar
        // has asked, the app is not in the Accessibility list to be switched on.
        BOOL accessibilityMissing = !accessibilityAllowed && !rmmInputTrusted();
        if (!screenMissing && !accessibilityMissing) return;

        if (!chat || !chat.window || permissionAlert) return;
        NSAlert *alert = [[NSAlert alloc] init];
        permissionAlert = alert;
        alert.alertStyle = NSAlertStyleWarning;
        alert.messageText = @"OpenRMM Remote needs permission";
        if (screenMissing && accessibilityMissing) {
            alert.informativeText = @"Allow Screen & System Audio Recording to share the display and Accessibility to control the keyboard and mouse. Reopen the remote session after enabling them.";
        } else if (screenMissing) {
            alert.informativeText = @"Allow Screen & System Audio Recording for OpenRMM Remote, then reopen the remote session.";
        } else {
            alert.informativeText = @"Allow Accessibility for OpenRMM Remote to use the keyboard, mouse, paste shortcut and Force Quit shortcut.";
        }

        NSMutableArray *panes = [NSMutableArray array];
        if (screenMissing) {
            [alert addButtonWithTitle:@"Screen Recording…"];
            [panes addObject:@"Privacy_ScreenCapture"];
        }
        if (accessibilityMissing) {
            [alert addButtonWithTitle:@"Accessibility…"];
            [panes addObject:@"Privacy_Accessibility"];
        }
        [alert addButtonWithTitle:@"Later"];
        NSArray *paneChoices = [[panes copy] autorelease];
        [NSApp activateIgnoringOtherApps:YES];
        [chat.window makeKeyAndOrderFront:nil];
        [alert beginSheetModalForWindow:chat.window completionHandler:^(NSModalResponse response) {
            NSInteger index = response - NSAlertFirstButtonReturn;
            if (index >= 0 && index < (NSInteger)paneChoices.count) {
                rmmOpenPrivacyPane([paneChoices objectAtIndex:(NSUInteger)index]);
            }
            [permissionAlert release];
            permissionAlert = nil;
        }];
    });
}

void rmmUIRun(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
        [NSApp run];
    }
}
void rmmUIStop(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [NSApp stop:nil];
        [NSApp postEvent:[NSEvent otherEventWithType:NSEventTypeApplicationDefined location:NSZeroPoint
            modifierFlags:0 timestamp:0 windowNumber:0 context:nil subtype:0 data1:0 data2:0] atStart:YES];
    });
}
void rmmChatOpen(const char *selfName, const char *techName, const char *title, const void *logoData, int logoLen) {
    NSString *label = [[NSString alloc] initWithUTF8String:selfName ? selfName : ""];
    if (!label.length) { [label release]; label = [@"You" copy]; }
    NSString *tLabel = [[NSString alloc] initWithUTF8String:techName ? techName : ""];
    if (!tLabel.length) { [tLabel release]; tLabel = [@"Technician" copy]; }
    NSString *wTitle = [[NSString alloc] initWithUTF8String:title ? title : ""];
    NSData *pngCopy = (logoData && logoLen > 0) ? [[NSData alloc] initWithBytes:logoData length:(NSUInteger)logoLen] : nil;
    dispatch_sync(dispatch_get_main_queue(), ^{
        [selfLabel release];
        selfLabel = label;
        [techLabel release];
        techLabel = tLabel;
        [customBrandLogo release];
        customBrandLogo = nil;
        if (pngCopy) {
            customBrandLogo = [[NSImage alloc] initWithData:pngCopy];
            if (customBrandLogo) {
                [NSApp setApplicationIconImage:customBrandLogo];
            }
        }
        chat = [[RMMChatController alloc] initWithTitle:wTitle logo:customBrandLogo];
    });
    [wTitle release];
    [pngCopy release];
}
void rmmBannerOpen(const char *text) {
    NSString *msg = [[NSString alloc] initWithUTF8String:text ? text : "Remote session active"];
    if (!msg || !msg.length) {
        [msg release];
        msg = [@"Remote session active" copy];
    }
    dispatch_async(dispatch_get_main_queue(), ^{
        if (sessionBannerWindow) {
            [sessionBannerWindow orderOut:nil];
            [sessionBannerWindow release];
            sessionBannerWindow = nil;
        }
        NSScreen *screen = [NSScreen mainScreen];
        NSRect vf = screen ? screen.visibleFrame : NSMakeRect(0, 0, 1280, 720);
        CGFloat w = 176.0, h = 24.0;
        CGFloat x = vf.origin.x + (vf.size.width - w) / 2.0;
        CGFloat y = NSMaxY(vf) - h - 6.0;
        NSWindow *win = [[NSWindow alloc] initWithContentRect:NSMakeRect(x, y, w, h)
            styleMask:NSWindowStyleMaskBorderless backing:NSBackingStoreBuffered defer:NO];
        win.opaque = NO;
        win.backgroundColor = [NSColor clearColor];
        win.hasShadow = YES;
        win.ignoresMouseEvents = YES;
        win.level = NSStatusWindowLevel;
        win.releasedWhenClosed = NO;
        win.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorStationary | NSWindowCollectionBehaviorFullScreenAuxiliary;

        NSView *pill = [[[NSView alloc] initWithFrame:NSMakeRect(0, 0, w, h)] autorelease];
        pill.wantsLayer = YES;
        pill.layer.cornerRadius = 12.0;
        pill.layer.backgroundColor = [NSColor colorWithSRGBRed:0.094 green:0.094 blue:0.102 alpha:0.82].CGColor;
        pill.layer.borderWidth = 1.0;
        pill.layer.borderColor = [NSColor colorWithWhite:1.0 alpha:0.14].CGColor;

        NSTextField *lbl = [[[NSTextField alloc] initWithFrame:NSMakeRect(0, 4, w, 16)] autorelease];
        lbl.stringValue = msg;
        lbl.alignment = NSTextAlignmentCenter;
        lbl.editable = NO;
        lbl.selectable = NO;
        lbl.bordered = NO;
        lbl.drawsBackground = NO;
        lbl.textColor = [NSColor colorWithSRGBRed:0.92 green:0.92 blue:0.94 alpha:1];
        lbl.font = [NSFont systemFontOfSize:11.5 weight:NSFontWeightMedium];
        [pill addSubview:lbl];

        win.contentView = pill;
        [win orderFront:nil];
        sessionBannerWindow = win;
    });
    [msg release];
}
void rmmBannerClose(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (sessionBannerWindow) {
            [sessionBannerWindow orderOut:nil];
            [sessionBannerWindow release];
            sessionBannerWindow = nil;
        }
    });
}
void rmmApprovalPrompt(const char *title, const char *message, const void *logoData, int logoLen, int timeoutSec) {
    NSString *wTitle = [[NSString alloc] initWithUTF8String:title ? title : "Remote access request"];
    if (!wTitle || !wTitle.length) {
        [wTitle release];
        wTitle = [@"Remote access request" copy];
    }
    NSString *wMsg = [[NSString alloc] initWithUTF8String:message ? message : "A technician is requesting remote desktop access to this computer."];
    if (!wMsg || !wMsg.length) {
        [wMsg release];
        wMsg = [@"A technician is requesting remote desktop access to this computer." copy];
    }
    NSData *pngCopy = (logoData && logoLen > 0) ? [[NSData alloc] initWithBytes:logoData length:(NSUInteger)logoLen] : nil;
    dispatch_async(dispatch_get_main_queue(), ^{
        if (approvalController) {
            // Break NSTimer -> target retain cycle and dismiss any prior dialog before releasing.
            [approvalController.timer invalidate];
            approvalController.timer = nil;
            [approvalController.window orderOut:nil];
            approvalController.finished = YES;
            [approvalController release];
            approvalController = nil;
        }
        NSImage *img = pngCopy ? [[[NSImage alloc] initWithData:pngCopy] autorelease] : nil;
        if (img) {
            [NSApp setApplicationIconImage:img];
        }
        approvalController = [[RMMApprovalController alloc] initWithTitle:wTitle message:wMsg logo:img timeoutSec:timeoutSec];
    });
    [wTitle release];
    [wMsg release];
    [pngCopy release];
}
void rmmApprovalCancel(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (approvalController) {
            [approvalController finishWithCode:4];
            [approvalController release];
            approvalController = nil;
        }
    });
}
void rmmChatAppend(const char *text, int role) {
    // Copy before dispatching; the caller frees its C string immediately.
    NSString *value = [[NSString alloc] initWithUTF8String:text];
    dispatch_async(dispatch_get_main_queue(), ^{ if (value) [chat append:value role:role]; });
    [value release];
}
void rmmChatClose(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (permissionAlert && chat.window.attachedSheet) {
            [chat.window endSheet:chat.window.attachedSheet returnCode:NSModalResponseCancel];
        }
        [chat.window orderOut:nil];
        [chat release];
        chat = nil;
    });
}

// The technician's clipboard, pushed into this Mac's pasteboard so a paste in
// the remote session produces what they copied on their own machine. Declaring
// a new owner is required before writing: a pasteboard's contents belong to
// whoever cleared it last, and writing without clearing is ignored.
int rmmSetClipboard(const char *text) {
    NSString *value = [[NSString alloc] initWithUTF8String:text];
    if (!value) return 0;
    __block BOOL written = NO;
    void (^writeClipboard)(void) = ^{
        NSPasteboard *board = [NSPasteboard generalPasteboard];
        [board clearContents];
        written = [board setString:value forType:NSPasteboardTypeString];
    };
    if ([NSThread isMainThread]) writeClipboard();
    else dispatch_sync(dispatch_get_main_queue(), writeClipboard);
    [value release];
    return written ? 1 : 0;
}

// The endpoint's clipboard, read for mirroring to the technician. Returns a
// copy the caller frees; NULL when there is no text (an image, or empty).
char *rmmReadClipboard(void) {
    __block char *out = NULL;
    dispatch_sync(dispatch_get_main_queue(), ^{
        NSString *value = [[NSPasteboard generalPasteboard] stringForType:NSPasteboardTypeString];
        if (!value) return;
        const char *utf8 = [value UTF8String];
        if (utf8) out = strdup(utf8);
    });
    return out;
}
