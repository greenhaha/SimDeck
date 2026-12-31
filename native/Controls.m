// Per-device worker. No global mouse hooks, window coordinates or Accessibility
// permission. Keep the private simulator connection out of both UI and Frames.
#import <Foundation/Foundation.h>
#import <dlfcn.h>
#import <mach/mach.h>
#import <poll.h>
#import <unistd.h>
#import <xpc/xpc.h>

@interface NSObject (DeckDevice)
+ (id)sharedServiceContextForDeveloperDir:(NSString *)dir error:(NSError **)error;
- (id)defaultDeviceSetWithError:(NSError **)error;
- (NSArray *)availableDevices;
- (NSUUID *)UDID;
- (mach_port_t)lookup:(NSString *)name error:(NSError **)error;
@end

static const char *service = "com.apple.coredevice.feature.remote.hid.digitizer";
static xpc_connection_t linkToDevice;
static BOOL touching;
static unsigned lastX, lastY;
static double began;

static xpc_object_t envelope(const char *kind, xpc_object_t body, bool barrier) {
    xpc_object_t m = xpc_dictionary_create_empty();
    xpc_dictionary_set_string(m, "featureIdentifier", service);
    xpc_dictionary_set_string(m, "messageType", kind);
    xpc_dictionary_set_bool(m, "isBarrier", barrier);
    xpc_dictionary_set_value(m, "payload", body);
    return m;
}
static xpc_object_t button(bool home, unsigned usage, bool down, bool barrier) {
    xpc_object_t p = xpc_dictionary_create_empty();
    if (home) xpc_dictionary_set_uint64(p, "usagePage", 12);
    xpc_dictionary_set_uint64(p, "usageCode", usage);
    xpc_dictionary_set_uint64(p, "state", down ? 1 : 2);
    return envelope(home ? "IndigoButtonEvent" : "IndigoKeyboardButtonEvent", p, barrier);
}
// Service lookup alone can succeed before the simulator's input daemon is ready.
static BOOL handshake(void) {
    dispatch_semaphore_t reply = dispatch_semaphore_create(0);
    xpc_connection_send_message_with_reply(linkToDevice, button(false,0,false,true),
        dispatch_get_global_queue(QOS_CLASS_USER_INITIATED,0), ^(xpc_object_t event) {
            if (xpc_get_type(event) == XPC_TYPE_DICTIONARY) dispatch_semaphore_signal(reply);
        });
    return dispatch_semaphore_wait(reply, dispatch_time(DISPATCH_TIME_NOW, 3*NSEC_PER_SEC)) == 0;
}

static int connectDevice(NSString *dir, NSString *uid) {
    if (!dlopen("/Library/Developer/PrivateFrameworks/CoreSimulator.framework/CoreSimulator", RTLD_NOW)) return 2;
    NSError *error = nil;
    id ctx = [NSClassFromString(@"SimServiceContext") sharedServiceContextForDeveloperDir:dir error:&error];
    id set = [ctx defaultDeviceSetWithError:&error];
    id device = nil;
    for (id d in [set availableDevices]) {
        if ([[[d UDID] UUIDString] isEqualToString:uid]) { device = d; break; }
    }
    if (!device) return 3;
    typedef xpc_endpoint_t (*CreateEndpoint)(mach_port_t, uint64_t, uint64_t) __attribute__((ns_returns_retained));
    CreateEndpoint create = dlsym(RTLD_DEFAULT,"xpc_endpoint_create_mach_port_4sim");
    void (*enable)(xpc_connection_t) = dlsym(RTLD_DEFAULT,"xpc_connection_enable_sim2host_4sim");
    if (!enable || !create || ![device respondsToSelector:@selector(lookup:error:)]) return 2;
    mach_port_t port = [device lookup:@(service) error:&error];
    if (!MACH_PORT_VALID(port)) return 4;
    xpc_endpoint_t endpoint = create(port,0,0);
    if (!endpoint) return 4;
    linkToDevice = xpc_connection_create_from_endpoint(endpoint);
    if (!linkToDevice) return 4;
    enable(linkToDevice);
    xpc_connection_set_event_handler(linkToDevice, ^(xpc_object_t e) {
        // A new connection cannot continue the old finger or keyboard state.
        if (xpc_get_type(e) == XPC_TYPE_ERROR) _exit(5);
    });
    xpc_connection_resume(linkToDevice);
    if (!handshake()) return 6;
    usleep(200000);
    return 0;
}

static void touch(unsigned phase, unsigned x, unsigned y) {
    if (phase == 0) began = NSProcessInfo.processInfo.systemUptime;
    if (phase == 2) {
        double delay = 0.032 - (NSProcessInfo.processInfo.systemUptime - began);
        if (delay > 0) usleep((useconds_t)(delay * 1000000));
    }
    xpc_object_t p = xpc_dictionary_create_empty();
    xpc_object_t position = xpc_dictionary_create_empty();
    xpc_dictionary_set_double(position, "x", x/1000000.);
    xpc_dictionary_set_double(position, "y", y/1000000.);
    xpc_dictionary_set_value(p,"pointOne",position);
    xpc_dictionary_set_uint64(p,"eventType",phase);
    xpc_dictionary_set_uint64(p,"edge",0);
    xpc_dictionary_set_uint64(p,"target",0);
    xpc_connection_send_message(linkToDevice, envelope("IndigoDigitizerEvent",p,false));
    touching = phase != 2;
    lastX = x; lastY = y;
}
static void releaseFinger(void) {
    if (touching) touch(2,lastX,lastY);
}
static void key(bool home, unsigned code, unsigned modifier) {
    if (modifier) xpc_connection_send_message(linkToDevice,button(false,modifier,true,false));
    xpc_connection_send_message(linkToDevice,button(home,code,true,false));
    usleep(home ? 60000 : 7000);
    xpc_connection_send_message(linkToDevice,button(home,code,false,false));
    if (modifier) xpc_connection_send_message(linkToDevice,button(false,modifier,false,false));
}
static bool execute(char *line) {
    unsigned a = 0, b = 0;
    switch (line[0]) {
        case 'D': case 'M': case 'U':
            if (sscanf(line+1,"%u %u",&a,&b)!=2 || a>1000000 || b>1000000) return false;
            if (line[0]=='D') releaseFinger();
            else if (!touching) return false;
            touch(line[0]=='D' ? 0 : line[0]=='M' ? 1 : 2, a, b);
            break;
        case 'R': releaseFinger(); break;
        case 'H': releaseFinger(); key(true,0x40,0); break;
        case 'K':
            if (sscanf(line+1,"%u %u",&a,&b)!=2 || a<4 || a>82 || (b && b!=225 && b!=227)) return false;
            key(false,a,b);
            break;
        case 'P': return handshake();
        default: return false;
    }
    return true;
}
int main(int argc, char **argv) {
    if (argc!=3) return 1;
    @autoreleasepool {
        @try {
            int result = connectDevice(@(argv[1]),@(argv[2]));
            if (result) return result;
            setbuf(stdin,NULL);
            setbuf(stdout,NULL);
            puts("ok");
            char line[96];
            struct pollfd input = {STDIN_FILENO,POLLIN,0};
            while (true) @autoreleasepool {
                // A stalled web view must not leave a contact down indefinitely.
                int ready = poll(&input,1,touching ? 4500 : -1);
                if (ready<0 && errno==EINTR) continue;
                if (ready==0) { releaseFinger(); continue; }
                if (ready<0 || !fgets(line,sizeof(line),stdin)) break;
                puts(execute(line) ? "ok" : "error");
            }
            releaseFinger();
            usleep(80000);
            return 0;
        } @catch (NSException *e) { return 7; }
    }
}
