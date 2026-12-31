// Optional, isolated fast path. The host falls back to simctl if the installed
// CoreSimulator doesn't provide this read-only interface.
#import <Foundation/Foundation.h>
#import <CoreImage/CoreImage.h>
#import <IOSurface/IOSurface.h>
#import <dlfcn.h>
#import <unistd.h>

@interface NSObject (SimulatorSurface)
+ (id)sharedServiceContextForDeveloperDir:(NSString *)directory error:(NSError **)error;
- (id)defaultDeviceSetWithError:(NSError **)error;
- (NSArray *)availableDevices;
- (NSUUID *)UDID;
- (id)io;
- (NSArray *)ioPorts;
- (id)descriptor;
- (IOSurfaceRef)framebufferSurface;
@end

static int run(NSString *root, NSString *uid) {
    if (!dlopen("/Library/Developer/PrivateFrameworks/CoreSimulator.framework/CoreSimulator", RTLD_NOW)) return 2;
    NSError *error = nil;
    id context = [NSClassFromString(@"SimServiceContext") sharedServiceContextForDeveloperDir:root error:&error];
    id deviceSet = [context defaultDeviceSetWithError:&error];
    id display = nil;
    for (id device in [deviceSet availableDevices]) {
        if (![[[device UDID] UUIDString] isEqual:uid]) continue;
        for (id port in [[device io] ioPorts]) {
            id desc = [port descriptor];
            if ([desc respondsToSelector:@selector(framebufferSurface)] && [desc framebufferSurface]) {
                display = desc;
                break;
            }
        }
        break;
    }
    if (!display) return 3;
    CIContext *ci = [CIContext contextWithOptions:@{kCIContextCacheIntermediates:@NO}];
    CGColorSpaceRef space = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    NSDictionary *opts = @{(__bridge NSString *)kCGImageDestinationLossyCompressionQuality:@0.82};
    uint32_t previousID = 0, seed = 0;
    NSTimeInterval last = 0;
    int req;
    // Low bit forces refresh; upper bits encode the short edge in 16px units, reply with little endian length and a JPEG.
    // Identical frames use zero length. Refresh periodically even on a stale seed.
    while ((req = getchar()) != EOF) @autoreleasepool {
        IOSurfaceRef surface = [display framebufferSurface];
        if (!surface) return 4;
        uint32_t currentID = IOSurfaceGetID(surface), currentSeed = IOSurfaceGetSeed(surface);
        NSTimeInterval now = NSProcessInfo.processInfo.systemUptime;
        // Host and simulator display clocks drift. During motion a capture can
        // land just before the next surface flip. Give it up to ~3 ms rather
        // than dropping a whole display interval. Never spin on a still frame.
        if (!(req & 1) && now - last < 0.022) {
            NSTimeInterval deadline = now + 0.003;
            for (int i = 0; i < 5 && now < deadline && currentID == previousID && currentSeed == seed; i++) {
                usleep(500);
                surface = [display framebufferSurface];
                if (!surface) return 4;
                currentID = IOSurfaceGetID(surface);
                currentSeed = IOSurfaceGetSeed(surface);
                now = NSProcessInfo.processInfo.systemUptime;
            }
        }
        uint32_t n = 0;
        NSData *jpeg = nil;
        if ((req & 1) || currentID != previousID || currentSeed != seed || now - last > 0.7) {
            CIImage *frame = [CIImage imageWithIOSurface:surface];
            CGFloat width = MIN(CGRectGetWidth(frame.extent), CGRectGetHeight(frame.extent));
            CGFloat scale = MIN(1.0, MAX(192, (req >> 1) * 16) / width);
            if (scale < 1) frame = [frame imageByApplyingTransform:CGAffineTransformMakeScale(scale,scale)];
            jpeg = [ci JPEGRepresentationOfImage:frame colorSpace:space options:opts];
            if (jpeg.length == 0) return 5;
            previousID = currentID; seed = currentSeed; last = now;
            n = CFSwapInt32HostToLittle((uint32_t)jpeg.length);
        }
        if (fwrite(&n, 4, 1, stdout) != 1) break;
        if (jpeg && fwrite(jpeg.bytes, 1, jpeg.length, stdout) != jpeg.length) break;
        fflush(stdout);
    }
    CGColorSpaceRelease(space);
    return 0;
}
int main(int argc, char **argv) {
    if (argc != 3) return 1;
    @autoreleasepool {
        @try { return run(@(argv[1]), @(argv[2])); }
        @catch (NSException *exception) { return 6; }
    }
}
