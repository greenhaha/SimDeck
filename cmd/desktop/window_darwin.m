#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

@interface DeckWindow:NSWindow
@property(nonatomic,strong) NSEvent *lastDown;
@end
@implementation DeckWindow
- (void)sendEvent:(NSEvent *)event {
    if(event.type==NSEventTypeLeftMouseDown) self.lastDown=event;
    [super sendEvent:event];
}
@end

@interface DeckHost:NSObject <NSWindowDelegate, NSApplicationDelegate, WKScriptMessageHandler, WKNavigationDelegate>
@property(nonatomic,strong) DeckWindow *window;
@property(nonatomic,strong) NSURL *url;
@property(nonatomic,weak) WKWebView *browser;
@property(nonatomic) BOOL chinese;
@end

@implementation DeckHost
- (void)installMenu:(BOOL)chinese {
    self.chinese=chinese;
    NSMenu *menu=[NSMenu new];
    NSMenuItem *appItem=[menu addItemWithTitle:@"SimDeck" action:nil keyEquivalent:@""];
    NSMenu *am=[NSMenu new]; appItem.submenu=am;
    [am addItemWithTitle:(chinese ? @"关于 SimDeck" : @"About SimDeck") action:@selector(orderFrontStandardAboutPanel:) keyEquivalent:@""];
    [am addItem:NSMenuItem.separatorItem];
    NSMenuItem *prefs=[am addItemWithTitle:(chinese ? @"偏好设置…" : @"Preferences…") action:@selector(showPreferences:) keyEquivalent:@","];
    [am addItem:NSMenuItem.separatorItem];
    [am addItemWithTitle:(chinese ? @"隐藏 SimDeck" : @"Hide SimDeck") action:@selector(hide:) keyEquivalent:@"h"];
    [am addItemWithTitle:(chinese ? @"退出 SimDeck" : @"Quit SimDeck") action:@selector(terminate:) keyEquivalent:@"q"];
    NSMenuItem *edit=[menu addItemWithTitle:(chinese ? @"编辑" : @"Edit") action:nil keyEquivalent:@""];
    NSMenu *em=[[NSMenu alloc] initWithTitle:(chinese ? @"编辑" : @"Edit")];edit.submenu=em;
    [em addItemWithTitle:(chinese ? @"剪切" : @"Cut") action:@selector(cut:) keyEquivalent:@"x"];
    [em addItemWithTitle:(chinese ? @"复制" : @"Copy") action:@selector(copy:) keyEquivalent:@"c"];
    [em addItemWithTitle:(chinese ? @"粘贴" : @"Paste") action:@selector(paste:) keyEquivalent:@"v"];
    [em addItemWithTitle:(chinese ? @"全选" : @"Select All") action:@selector(selectAll:) keyEquivalent:@"a"];
    NSMenuItem *win=[menu addItemWithTitle:(chinese ? @"窗口" : @"Window") action:nil keyEquivalent:@""];
    NSMenu *wm=[[NSMenu alloc] initWithTitle:(chinese ? @"窗口" : @"Window")];win.submenu=wm;
    [wm addItemWithTitle:(chinese ? @"最小化" : @"Minimize") action:@selector(performMiniaturize:) keyEquivalent:@"m"];
    [wm addItemWithTitle:(chinese ? @"关闭" : @"Close") action:@selector(performClose:) keyEquivalent:@"w"];
    NSApp.mainMenu=menu;
    prefs.target=self;
}
- (void)applicationDidFinishLaunching:(NSNotification *)note {
    [NSApp setAppearance:[NSAppearance appearanceNamed:NSAppearanceNameAqua]];
    NSRect available = NSScreen.mainScreen.visibleFrame;
    NSRect frame = NSMakeRect(0,0,MIN(1450,available.size.width*0.92),MIN(960,available.size.height*0.92));
    NSUInteger flags=NSWindowStyleMaskTitled|NSWindowStyleMaskFullSizeContentView|NSWindowStyleMaskClosable|NSWindowStyleMaskMiniaturizable|NSWindowStyleMaskResizable;
    DeckWindow *w=[[DeckWindow alloc] initWithContentRect:frame styleMask:flags backing:NSBackingStoreBuffered defer:NO];
    self.window=w; w.delegate=self;
    w.title=@"SimDeck"; w.titleVisibility=NSWindowTitleHidden;
    w.titlebarAppearsTransparent=YES; w.titlebarSeparatorStyle=NSTitlebarSeparatorStyleNone;
    w.movableByWindowBackground=NO;
    w.releasedWhenClosed=NO;
    w.minSize=NSMakeSize(780,560);
    w.backgroundColor=[NSColor colorWithWhite:0.98 alpha:1];
    [w center]; [w setFrameAutosaveName:@"SimDeck.Main"];
    WKWebViewConfiguration *cfg=[WKWebViewConfiguration new];
    cfg.websiteDataStore=[WKWebsiteDataStore nonPersistentDataStore];
    [cfg.userContentController addScriptMessageHandler:self name:@"host"];
    WKWebView *view=[[WKWebView alloc] initWithFrame:w.contentView.bounds configuration:cfg];
    view.autoresizingMask=NSViewWidthSizable|NSViewHeightSizable;
    view.navigationDelegate=self;
    self.browser=view;
    [w.contentView addSubview:view];
    [view loadRequest:[NSURLRequest requestWithURL:self.url]];
    [w makeKeyAndOrderFront:nil];
    [NSApp activateIgnoringOtherApps:YES];
}
- (void)webView:(WKWebView *)view decidePolicyForNavigationAction:(WKNavigationAction *)action decisionHandler:(void (^)(WKNavigationActionPolicy))handler {
    NSURL *next=action.request.URL;
    BOOL local=[next.host isEqualToString:self.url.host] && [next.port isEqual:self.url.port] && [next.scheme isEqual:@"http"];
    handler(local ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
}
- (void)userContentController:(WKUserContentController *)controller didReceiveScriptMessage:(WKScriptMessage *)msg {
    if(!msg.frameInfo.mainFrame)return;
    if ([msg.body isEqual:@"drag"] && self.window.lastDown) {
        if (self.window.lastDown.clickCount==2) [self.window zoom:nil];
        else if (NSEvent.pressedMouseButtons & 1) [self.window performWindowDragWithEvent:self.window.lastDown];
    } else if ([msg.body isEqual:@"preferences"]) {
        NSDictionary *settings=[NSUserDefaults.standardUserDefaults dictionaryForKey:@"Preferences"]?:@{};
        NSData *data=[NSJSONSerialization dataWithJSONObject:settings options:0 error:nil];
        NSString *js=[NSString stringWithFormat:@"applyPreferences(%@)",[[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding]];
        [msg.webView evaluateJavaScript:js completionHandler:nil];
    } else if ([msg.body isEqual:@"language:zh-CN"] || [msg.body isEqual:@"language:en"]) {
        BOOL chinese=[msg.body isEqual:@"language:zh-CN"];
        if (self.chinese!=chinese) [self installMenu:chinese];
    } else if ([msg.body isKindOfClass:NSDictionary.class]) {
        id choice=msg.body[@"language"];
        if (choice && ![@[@"auto", @"zh-CN", @"en"] containsObject:choice]) return;
        [NSUserDefaults.standardUserDefaults setObject:msg.body forKey:@"Preferences"];
    }
}
- (void)showPreferences:(id)sender {
    [self.window makeKeyAndOrderFront:nil];
    [self.browser evaluateJavaScript:@"if (typeof settings === 'function') settings()" completionHandler:nil];
}
- (void)windowWillClose:(NSNotification *)n {
    [NSApp stop:nil];
    [NSApp postEvent:[NSEvent otherEventWithType:NSEventTypeApplicationDefined location:NSZeroPoint modifierFlags:0 timestamp:0 windowNumber:0 context:nil subtype:0 data1:0 data2:0] atStart:NO];
}
- (NSApplicationTerminateReply)applicationShouldTerminate:(NSApplication *)app {
    [self.window close];
    return NSTerminateCancel;
}
@end

void runDeck(const char *url) {
    @autoreleasepool{
        NSApplication *app=NSApplication.sharedApplication;
        [app setActivationPolicy:NSApplicationActivationPolicyRegular];
        DeckHost *host=[DeckHost new];host.url=[NSURL URLWithString:@(url)];
        app.delegate=host;
        NSString *choice=[NSUserDefaults.standardUserDefaults dictionaryForKey:@"Preferences"][@"language"];
        BOOL systemChinese=[NSLocale.preferredLanguages.firstObject.lowercaseString hasPrefix:@"zh"];
        [host installMenu:[choice isEqual:@"zh-CN"] || (![choice isEqual:@"en"] && systemChinese)];
        [app run];
        app.delegate=nil;
    }
}

char *pickDirectory(const char *title,const char *start) {
    __block char *path=NULL;
    dispatch_sync(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            if (!NSApp.running) return;
            NSOpenPanel *panel = NSOpenPanel.openPanel;
            BOOL chinese=((DeckHost *)NSApp.delegate).chinese;
            NSString *message = @(title);
            if (!chinese && [message isEqual:@"选择截屏文件夹"]) message = @"Choose screenshot folder";
            if (!chinese && [message isEqual:@"选择录屏文件夹"]) message = @"Choose recording folder";
            panel.message = message;
            panel.prompt = chinese ? @"选择" : @"Choose";
            panel.canChooseDirectories = YES;
            panel.canChooseFiles = NO;
            panel.canCreateDirectories = YES;
            panel.allowsMultipleSelection = NO;
            panel.directoryURL = [NSURL fileURLWithPath:@(start) isDirectory:YES];
            if ([panel runModal]==NSModalResponseOK && panel.URL.isFileURL)
                path=strdup(panel.URL.fileSystemRepresentation);
        }
    });
    return path;
}
