#import <Foundation/Foundation.h>
#import <CoreGraphics/CoreGraphics.h>
#import <VideoToolbox/VideoToolbox.h>
#import <CoreImage/CoreImage.h>
#import <stdatomic.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>


// CGVirtualDisplay is an undocumented CoreGraphics interface. Resolve classes
// at runtime so an incompatible OS can fail just the isolated display process.
@interface CGVirtualDisplayDescriptor : NSObject
@property(strong) dispatch_queue_t queue;
@property(copy) NSString *name;
@property CGPoint whitePoint, redPrimary, greenPrimary, bluePrimary;
@property unsigned int maxPixelsWide, maxPixelsHigh, vendorID, productID, serialNum;
@property CGSize sizeInMillimeters;
@end
@interface CGVirtualDisplayMode : NSObject
- (instancetype)initWithWidth:(NSUInteger)width height:(NSUInteger)height refreshRate:(double)rate;
@end
@interface CGVirtualDisplaySettings : NSObject
@property(copy) NSArray *modes;
@property unsigned int hiDPI;
@end
@interface CGVirtualDisplay : NSObject
- (instancetype)initWithDescriptor:(CGVirtualDisplayDescriptor *)desc;
- (BOOL)applySettings:(CGVirtualDisplaySettings *)settings;
@property(readonly) CGDirectDisplayID displayID;
@end

static CGVirtualDisplay *monitor;
static BOOL wantsRetina;
static int monitorWidth, monitorHeight;
static SCStream *captureStream;

static BOOL setMonitorMode(int w, int h, BOOL retina);

static BOOL createMonitor(int slot, int w, int h, BOOL retina, int maxEdge) {
    CGVirtualDisplayDescriptor *d = [NSClassFromString(@"CGVirtualDisplayDescriptor") new];
    d.name = [NSString stringWithFormat:@"Remote Screen %d", slot];
    d.queue = dispatch_get_main_queue();
    d.vendorID = 0x5253;
    d.productID = retina ? 0x102 : 0x101;
    d.serialNum = slot;
    d.sizeInMillimeters = CGSizeMake(w * 25.4 / 110, h * 25.4 / 110);
    // The same display can switch between windowed and fullscreen modes.
    d.maxPixelsWide = maxEdge;
    d.maxPixelsHigh = maxEdge;
    d.whitePoint = CGPointMake(0.3127, 0.329);
    d.redPrimary = CGPointMake(0.64, 0.33);
    d.greenPrimary = CGPointMake(0.30, 0.60);
    d.bluePrimary = CGPointMake(0.15, 0.06);
    monitor = [[NSClassFromString(@"CGVirtualDisplay") alloc] initWithDescriptor:d];
    return setMonitorMode(w,h,retina);
}

static BOOL setMonitorMode(int w, int h, BOOL retina) {
    CGVirtualDisplayMode *mode = [[NSClassFromString(@"CGVirtualDisplayMode") alloc]
        initWithWidth:(retina ? w/2 : w) height:(retina ? h/2 : h) refreshRate:60];
    if (!monitor || !mode) return NO;
    CGVirtualDisplaySettings *settings = [NSClassFromString(@"CGVirtualDisplaySettings") new];
    settings.hiDPI = retina;
    settings.modes = @[mode];
    if (!settings || ![monitor applySettings:settings]) return NO;
    monitorWidth = w;
    monitorHeight = h;
    wantsRetina = retina;
    return YES;
}

int hardwareHEVCEncoder(void) {
    @autoreleasepool {
        CFArrayRef list = NULL;
        if (VTCopyVideoEncoderList(NULL, &list)) return 0;
        for (NSDictionary *entry in CFBridgingRelease(list)) {
            if ([entry[(__bridge NSString *)kVTVideoEncoderList_CodecType] unsignedIntValue] == kCMVideoCodecType_HEVC &&
                [entry[(__bridge NSString *)kVTVideoEncoderList_IsHardwareAccelerated] boolValue]) return 1;
        }
        return 0;
    }
}

// Each helper has one negotiated codec. Exit 3 lets the parent distinguish
// a failed HEVC session from a display or Screen Recording error.
static BOOL useHEVC;
static void encoderFailed(void) { exit(useHEVC ? 3 : 1); }

// VideoToolbox outputs length-prefixed NAL units. Both RTP payloaders need
// Annex B with the current parameter sets before every random access frame.
static OSStatus parameterSet(CMFormatDescriptionRef format, size_t index, const uint8_t **bytes,
                             size_t *length, size_t *count, int *header) {
    if (useHEVC)
        return CMVideoFormatDescriptionGetHEVCParameterSetAtIndex(format,index,bytes,length,count,header);
    return CMVideoFormatDescriptionGetH264ParameterSetAtIndex(format,index,bytes,length,count,header);
}
static const uint8_t prefix[] = {0, 0, 0, 1};
static char repairFrame;
static void compressed(void *ctx, void *ref, OSStatus status, VTEncodeInfoFlags flags,
                       CMSampleBufferRef sample) {
    @autoreleasepool {
        if (status != noErr) { NSLog(@"Video encoding failed: %d", status); encoderFailed(); }
        if (!sample || !CMSampleBufferDataIsReady(sample)) return;
        CMFormatDescriptionRef format = CMSampleBufferGetFormatDescription(sample);
        CMBlockBufferRef data = CMSampleBufferGetDataBuffer(sample);
        if (!data) return;
        NSArray *attachments = (__bridge NSArray *)CMSampleBufferGetSampleAttachmentsArray(sample, false);
        BOOL sync = ![attachments.firstObject[(__bridge NSString *)kCMSampleAttachmentKey_NotSync] boolValue];
        NSMutableData *frame = [NSMutableData dataWithCapacity:CMBlockBufferGetDataLength(data) + 128];
        if (sync) {
            size_t count = 0;
            int header = 0;
            if (parameterSet(format, 0, NULL, NULL, &count, &header) || header != 4 || count < (useHEVC ? 3 : 2)) encoderFailed();
            for (size_t i=0; i<count; i++) {
                const uint8_t *bytes;
                size_t len;
                if (parameterSet(format, i, &bytes, &len, NULL, NULL)) encoderFailed();
                [frame appendBytes:prefix length:4];
                [frame appendBytes:bytes length:len];
            }
        }
        size_t offset = frame.length;
        size_t len = CMBlockBufferGetDataLength(data);
        [frame increaseLengthBy:len];
        uint8_t *body = (uint8_t *)frame.mutableBytes + offset;
        if (CMBlockBufferCopyDataBytes(data, 0, len, body)) exit(1);
        while (len >= 4) {
            uint32_t n;
            memcpy(&n, body, 4);
            n = CFSwapInt32BigToHost(n);
            if (n == 0 || n > len - 4) exit(1);
            memcpy(body, prefix, 4);
            len -= n + 4;
            body += n + 4;
        }
        if (len) exit(1);
        CMTime pts = CMSampleBufferGetPresentationTimeStamp(sample);
        int64_t us = CMTimeConvertScale(pts, 1000000, kCMTimeRoundingMethod_Default).value;
        flockfile(stdout);
        printf("%s %lu %lld\n", ref == &repairFrame ? "repair" : "video", (unsigned long)frame.length, us);
        if (fwrite(frame.bytes, 1, frame.length, stdout) != frame.length || fflush(stdout)) exit(0);
        funlockfile(stdout);
    }
}

static VTCompressionSessionRef encoder;
static dispatch_queue_t videoQueue;
static CVPixelBufferRef latest;
static CFTimeInterval lastEncode, lastChange;
static int refinements;
static BOOL enableDetail, enableRegions;
static int videoWidth, videoHeight;
static CGRect streamBounds;
extern void resetRegions(int width, int height);
extern void scanRegions(void *base, int stride, int height);

void emitTile(int id, void *data, int length) {
    flockfile(stdout);
    printf("tile %d %d\n",length,id);
    if ((length && fwrite(data,1,length,stdout)!=length) || fflush(stdout)) exit(0);
    funlockfile(stdout);
}
static int currentRate;
static atomic_int desiredRate;
static atomic_bool forceKey;

void controlEncoder(int kbps, int key) {
    atomic_store(&desiredRate, kbps);
    if (key) atomic_store(&forceKey, true);
}

static void setRate(int kbps) {
    currentRate = kbps;
    OSStatus status = VTSessionSetProperty(encoder, kVTCompressionPropertyKey_AverageBitRate,
                                           (__bridge CFNumberRef)@(kbps * 1000));
    if (status) { NSLog(@"Cannot update bitrate: %d", status); encoderFailed(); }
}

static void createEncoder(int width, int height, int kbps) {
    NSString *hardware = (__bridge NSString *)kVTVideoEncoderSpecification_RequireHardwareAcceleratedVideoEncoder;
    NSString *lowDelay = (__bridge NSString *)kVTVideoEncoderSpecification_EnableLowLatencyRateControl;
    BOOL hardwareRequired = NO;
    // HEVC uses standard real-time rate control. The H.264 low-delay
    // configuration queues substantially more frames with HEVC on M4.
    NSArray *specs = useHEVC ? @[@{hardware:@YES}] : @[@{hardware:@YES, lowDelay:@YES}, @{hardware:@YES}, @{}];
    CMVideoCodecType codec = useHEVC ? kCMVideoCodecType_HEVC : kCMVideoCodecType_H264;
    for (NSDictionary *spec in specs) {
        OSStatus status = VTCompressionSessionCreate(NULL, width, height, codec,
            (__bridge CFDictionaryRef)spec, NULL, NULL, compressed, NULL, &encoder);
        if (!status) { hardwareRequired = [spec[hardware] boolValue]; break; }
    }
    if (!encoder) { NSLog(@"No compatible VideoToolbox encoder available"); encoderFailed(); }
    VTSessionSetProperty(encoder, kVTCompressionPropertyKey_RealTime, kCFBooleanTrue);
    VTSessionSetProperty(encoder, kVTCompressionPropertyKey_AllowFrameReordering, kCFBooleanFalse);
    if (useHEVC) {
        if (VTSessionSetProperty(encoder, kVTCompressionPropertyKey_ProfileLevel, kVTProfileLevel_HEVC_Main_AutoLevel))
            encoderFailed();
    } else if (VTSessionSetProperty(encoder, kVTCompressionPropertyKey_ProfileLevel, kVTProfileLevel_H264_ConstrainedBaseline_AutoLevel))
        VTSessionSetProperty(encoder, kVTCompressionPropertyKey_ProfileLevel, kVTProfileLevel_H264_Baseline_AutoLevel);
    VTSessionSetProperty(encoder, kVTCompressionPropertyKey_ExpectedFrameRate, (__bridge CFNumberRef)@60);
    VTSessionSetProperty(encoder, kVTCompressionPropertyKey_MaxKeyFrameInterval, (__bridge CFNumberRef)@120);
    VTSessionSetProperty(encoder, kVTCompressionPropertyKey_MaxKeyFrameIntervalDuration, (__bridge CFNumberRef)@3);
    controlEncoder(kbps, 1);
    setRate(kbps);
    if (VTCompressionSessionPrepareToEncodeFrames(encoder)) encoderFailed();
    CFTypeRef active = NULL;
    VTSessionCopyProperty(encoder, kVTCompressionPropertyKey_UsingHardwareAcceleratedVideoEncoder, NULL, &active);
    printf("encoder %d 0\n", hardwareRequired || (active && CFEqual(active, kCFBooleanTrue)));
    if (active) CFRelease(active);
    fflush(stdout);
}

// Only the serial video queue touches capture buffers during a resize.
static void replaceEncoder(int width, int height, BOOL retina, int encodedWidth, int encodedHeight) {
    if (latest) CVPixelBufferRelease(latest);
    latest = NULL;
    lastChange = 0;
    VTCompressionSessionCompleteFrames(encoder,kCMTimeInvalid);
    VTCompressionSessionInvalidate(encoder);
    CFRelease(encoder);
    encoder = NULL;
    videoWidth = encodedWidth;
    videoHeight = encodedHeight;
    if (enableRegions) resetRegions(videoWidth,videoHeight);
    printf("%s %d %d\n", retina ? "retina" : "screen", width, height);
    createEncoder(videoWidth,videoHeight,atomic_load(&desiredRate));
}

static void encode(CVPixelBufferRef pixels, CMTime pts, BOOL repair) {
    int rate = atomic_load(&desiredRate);
    if (rate != currentRate) setRate(rate);
    BOOL key = atomic_exchange(&forceKey, false);
    NSDictionary *options = key ? @{(__bridge NSString *)kVTEncodeFrameOptionKey_ForceKeyFrame:@YES} : nil;
    lastEncode = NSProcessInfo.processInfo.systemUptime;
    if (!CMTIME_IS_NUMERIC(pts)) pts = CMClockGetTime(CMClockGetHostTimeClock());
    static CMTime previous;
    if (CMTIME_IS_NUMERIC(previous) && CMTimeCompare(pts,previous)<=0)
        pts = CMTimeAdd(previous,CMTimeMake(1,90000));
    previous=pts;
    OSStatus err = VTCompressionSessionEncodeFrame(encoder, pixels, pts, CMTimeMake(1,60),
        (__bridge CFDictionaryRef)options, repair ? &repairFrame : NULL, NULL);
    if (err) { NSLog(@"Cannot submit frame: %d", err); encoderFailed(); }
}

static void updatePointer(int x, int y) {
    static int prevX=-2, prevY=-2, ticks=0;
    if (x==prevX && y==prevY && ++ticks<24) return;
    prevX=x; prevY=y; ticks=0;
    printf("cursor %d %d\n", x, y);
    fflush(stdout);
}

static dispatch_source_t clockSource;
static void schedule(dispatch_queue_t queue, int fps, dispatch_block_t tick) {
    clockSource = dispatch_source_create(DISPATCH_SOURCE_TYPE_TIMER, 0, 0, queue);
    dispatch_source_set_timer(clockSource, DISPATCH_TIME_NOW, NSEC_PER_SEC / fps, 500000);
    dispatch_source_set_event_handler(clockSource, tick);
    dispatch_resume(clockSource);
}

// The final predicted H.264 frame may have quantized text heavily. Once
// the display is quiet, refine it from the original full-color screen buffer.
// Encode off the capture queue and discard the result if motion resumed.
static void refreshDetail(void) {
    static CFTimeInterval submitted, attempted;
    static BOOL busy;
    CFTimeInterval now = NSProcessInfo.processInfo.systemUptime;
    if (!latest || busy || submitted==lastChange || now-lastChange<0.36 ||
        now-lastEncode<0.15 || now-attempted<1.25) return;
    busy=YES;
    submitted=lastChange;
    attempted=now;
    CVPixelBufferRef still = CVPixelBufferRetain(latest);
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_UTILITY,0), ^{
        @autoreleasepool {
            static CIContext *context;
            if (!context) context = [CIContext contextWithOptions:@{kCIContextCacheIntermediates:@NO}];
            CGColorSpaceRef srgb=CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
            NSData *png = [context PNGRepresentationOfImage:[CIImage imageWithCVPixelBuffer:still]
                                      format:kCIFormatRGBA8 colorSpace:srgb options:@{}];
            CGColorSpaceRelease(srgb);
            CVPixelBufferRelease(still);
            dispatch_async(videoQueue,^{
                busy=NO;
                if (submitted!=lastChange || !png.length || png.length>4*1024*1024) return;
                flockfile(stdout);
                printf("still %lu 0\n",(unsigned long)png.length);
                if (fwrite(png.bytes,1,png.length,stdout)!=png.length || fflush(stdout)) exit(0);
                funlockfile(stdout);
            });
        }
    });
}

static void pollDisplay(int width, int height) {
    @autoreleasepool {
        CGRect bounds = CGDisplayBounds(monitor.displayID);
        // Core Graphics can still have the geometry from before applySettings.
        if (!CGSizeEqualToSize(bounds.size,streamBounds.size)) bounds = streamBounds;
        CGEventRef event = CGEventCreate(NULL);
        if (!event) return;
        CGPoint pos = CGEventGetLocation(event);
        CFRelease(event);
        if (CGRectContainsPoint(bounds, pos)) {
            updatePointer((pos.x-bounds.origin.x)*width/bounds.size.width,
                          (pos.y-bounds.origin.y)*height/bounds.size.height);
        } else updatePointer(-1,-1);
        if (!latest) return;
        CFTimeInterval now = NSProcessInfo.processInfo.systemUptime;
        // Recover lost keyframes even on a completely still desktop.
        if (atomic_load(&forceKey) && now-lastEncode>0.016) {
            // An idle decoder refresh contains the same pixels as the still.
            encode(latest,kCMTimeInvalid,enableDetail);
        } else if (refinements<2 && now-lastChange>(refinements ? 0.18 : 0.08) && now-lastEncode>0.04) {
            // Give H.264 two chances to refine fine text during short pauses
            // and when a busy background makes the PNG too large to send.
            encode(latest,kCMTimeInvalid,NO);
            refinements++;
        }
        if (enableDetail && !enableRegions) refreshDetail();
    }
}

// Exercise the same encoder, feedback and cursor path without capture permission.
static void testPattern(int slot,int width,int height) {
    NSDictionary *attrs = @{(__bridge NSString *)kCVPixelBufferIOSurfacePropertiesKey:@{},
        (__bridge NSString *)kCVPixelBufferWidthKey:@(width), (__bridge NSString *)kCVPixelBufferHeightKey:@(height),
        (__bridge NSString *)kCVPixelBufferPixelFormatTypeKey:@(kCVPixelFormatType_32BGRA)};
    CVPixelBufferPoolRef pool = NULL;
    if (CVPixelBufferPoolCreate(NULL, NULL, (__bridge CFDictionaryRef)attrs, &pool)) exit(1);
    schedule(videoQueue,60,^{
        @autoreleasepool {
            static unsigned int frame;
            CVPixelBufferRef pixels;
            if (CVPixelBufferPoolCreatePixelBuffer(NULL,pool,&pixels)) return;
            CVPixelBufferLockBaseAddress(pixels,0);
            static const uint32_t colors[] = {0xfff5eede,0xfff2b143,0xffec623a,0xff8b4142,0xff305459,0xff202c35};
            uint32_t *base = CVPixelBufferGetBaseAddress(pixels);
            size_t stride = CVPixelBufferGetBytesPerRow(pixels)/4;
            int x = frame++*6%width;
            for (int col=0;col<width;col++) base[col] = abs(col-x)<3 ? 0xffffffff : colors[col*6/width];
            for (int y=1;y<height;y++) {
                uint32_t *row = base+y*stride;
                memcpy(row,base,width*4);
                if (y>=24 && y<56) for(int i=0;i<slot;i++) memset(row+24+i*42,0,32*4);
            }
            if (enableRegions) scanRegions(base,(int)stride*4,height);
            CVPixelBufferUnlockBaseAddress(pixels,0);
            encode(pixels,kCMTimeInvalid,NO);
            CVPixelBufferRelease(pixels);
            updatePointer(x,height/2);
        }
    });
    dispatch_source_set_cancel_handler(clockSource, ^{ CVPixelBufferPoolRelease(pool); });
}

static void startStream(int width, int height, int attempts);

// Main-queue state. At most one stream can be stopping or starting. Keep
// the last request if the user toggles fullscreen again during that time.
static BOOL transitioning;
static dispatch_block_t pendingResize;
static int patternSlot;
static void streamReady(void) {
    transitioning = NO;
    dispatch_block_t next = pendingResize;
    pendingResize = nil;
    if (next) next();
}

extern int switchMode(unsigned int id, int width, int height, int retina);
static BOOL applyMode(int width, int height, BOOL retina) {
    return setMonitorMode(width,height,retina) && switchMode(monitor.displayID,width,height,retina);
}

static void resizeOnMain(int width, int height, int retina, int encodedWidth, int encodedHeight) {
    if (patternSlot) {
        dispatch_async(videoQueue, ^{
            if (videoWidth == encodedWidth && videoHeight == encodedHeight) return;
            dispatch_source_cancel(clockSource);
            replaceEncoder(width,height,NO,encodedWidth,encodedHeight);
            testPattern(patternSlot,videoWidth,videoHeight);
        });
        return;
    }
    if (transitioning) {
        pendingResize = ^{ resizeOnMain(width,height,retina,encodedWidth,encodedHeight); };
        return;
    }
    if (width == monitorWidth && height == monitorHeight && retina == wantsRetina) return;
    transitioning = YES;
    SCStream *old = captureStream;
    captureStream = nil;
    [old stopCaptureWithCompletionHandler:^(NSError *error) {
        dispatch_async(dispatch_get_main_queue(), ^{
            // Don't destroy the virtual monitor: doing so moves its windows
            // onto the primary screen and loses its display arrangement.
            int oldWidth = monitorWidth, oldHeight = monitorHeight;
            BOOL oldRetina = wantsRetina;
            if (applyMode(width,height,retina)) {
                dispatch_sync(videoQueue, ^{ replaceEncoder(width,height,retina,encodedWidth,encodedHeight); });
            } else {
                NSLog(@"Could not switch virtual display mode, restoring previous size");
                if (!applyMode(oldWidth,oldHeight,oldRetina)) {
                    NSLog(@"Could not restore virtual display mode");
                    exit(1);
                }
            }
            startStream(videoWidth,videoHeight,15);
        });
    }];
}

void resizeDisplay(int width, int height, int retina, int encodedWidth, int encodedHeight) {
    dispatch_async(dispatch_get_main_queue(), ^{
        resizeOnMain(width,height,retina,encodedWidth,encodedHeight);
    });
}

void stopDisplay(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [captureStream stopCaptureWithCompletionHandler:^(NSError *error) {
            exit(0);
        }];
        if (!captureStream) exit(0);
    });
}

@interface Output : NSObject <SCStreamOutput, SCStreamDelegate>

@property int width, height;
@end

// Some complete samples are identical repaints. Compare only after a pause
// so normal video never needs to read the screen buffers back on the CPU.
static BOOL samePixels(CVPixelBufferRef a, CVPixelBufferRef b) {
    if (a == b) return YES;
    size_t height = CVPixelBufferGetHeight(a);
    size_t width = CVPixelBufferGetWidth(a);
    if (height != CVPixelBufferGetHeight(b) || width != CVPixelBufferGetWidth(b) ||
        CVPixelBufferGetPixelFormatType(a) != kCVPixelFormatType_32BGRA ||
        CVPixelBufferGetPixelFormatType(b) != kCVPixelFormatType_32BGRA) return NO;
    if (CVPixelBufferLockBaseAddress(a, kCVPixelBufferLock_ReadOnly)) return NO;
    BOOL equal = NO;
    if (!CVPixelBufferLockBaseAddress(b, kCVPixelBufferLock_ReadOnly)) {
        const uint8_t *p = CVPixelBufferGetBaseAddress(a), *q = CVPixelBufferGetBaseAddress(b);
        size_t strideA = CVPixelBufferGetBytesPerRow(a), strideB = CVPixelBufferGetBytesPerRow(b);
        equal = p && q;
        for (size_t y = 0; equal && y < height; y++)
            equal = !memcmp(p + y * strideA, q + y * strideB, width * 4);
        CVPixelBufferUnlockBaseAddress(b, kCVPixelBufferLock_ReadOnly);
    }
    CVPixelBufferUnlockBaseAddress(a, kCVPixelBufferLock_ReadOnly);
    return equal;
}

@implementation Output
- (void)stream:(SCStream *)stream didStopWithError:(NSError *)error {
    // WindowServer can interrupt the other streams when a sibling display
    // goes away. Reattach only to this monitor. Honor explicit user stops.
    dispatch_async(dispatch_get_main_queue(), ^{
        if (stream != captureStream) return;
        if (error.code == SCStreamErrorFailedApplicationConnectionInterrupted) {
            transitioning = YES;
            static NSTimeInterval last;
            static int failures;
            NSTimeInterval now = NSProcessInfo.processInfo.systemUptime;
            failures = now - last < 5 ? failures + 1 : 1;
            last = now;
            if (failures > 3) exit(1);
            dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 400 * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{
                startStream(self.width, self.height, 15);
            });
            return;
        }
        NSLog(@"Stream stopped: %@", error);
        exit(1);
    });
}
- (void)stream:(SCStream *)stream didOutputSampleBuffer:(CMSampleBufferRef)sample ofType:(SCStreamOutputType)type {
    @autoreleasepool {
        if (self.width != videoWidth || self.height != videoHeight || !CMSampleBufferIsValid(sample)) return;
        NSArray *info = (__bridge NSArray *)CMSampleBufferGetSampleAttachmentsArray(sample, false);
        NSNumber *status = info.firstObject[SCStreamFrameInfoStatus];
        if (!status || (status.intValue != SCFrameStatusComplete && status.intValue != SCFrameStatusStarted)) return;
        CVImageBufferRef pixels = CMSampleBufferGetImageBuffer(sample);
        if (!pixels) return;
        if (CGDisplayIsInMirrorSet(monitor.displayID) || !CGDisplayIsActive(monitor.displayID)) {
            NSLog(@"Display is mirrored or no longer active");
            exit(1);
        }
        if (latest && NSProcessInfo.processInfo.systemUptime - lastChange > 0.35 && samePixels(latest, pixels))
            return;
        if (enableRegions) {
            if (CVPixelBufferGetWidth(pixels) == self.width && CVPixelBufferGetHeight(pixels) == self.height &&
                CVPixelBufferGetPixelFormatType(pixels) == kCVPixelFormatType_32BGRA &&
                !CVPixelBufferLockBaseAddress(pixels,kCVPixelBufferLock_ReadOnly)) {
                scanRegions(CVPixelBufferGetBaseAddress(pixels),(int)CVPixelBufferGetBytesPerRow(pixels),self.height);
                CVPixelBufferUnlockBaseAddress(pixels,kCVPixelBufferLock_ReadOnly);
            } else {
                scanRegions(NULL,0,0);
            }
        }
        CVPixelBufferRelease(latest);
        latest = CVPixelBufferRetain(pixels);
        encode(pixels,CMSampleBufferGetPresentationTimeStamp(sample),NO);
        lastChange = lastEncode;
        refinements = 0;
    }
}
@end

static Output *output;
// WindowServer can choose a scaled mode remembered from a previous session.
// Explicitly select the virtual monitor's requested physical pixel size.
static BOOL ensureMode(CGDirectDisplayID target, int w, int h) {
    int logicalWidth = wantsRetina ? w / 2 : w;
    int logicalHeight = wantsRetina ? h / 2 : h;
    CGDisplayModeRef current = CGDisplayCopyDisplayMode(target);
    if (!current) return NO;
    BOOL matches = CGDisplayModeGetWidth(current) == logicalWidth &&
        CGDisplayModeGetHeight(current) == logicalHeight &&
        CGDisplayModeGetPixelWidth(current) == w && CGDisplayModeGetPixelHeight(current) == h;
    CGDisplayModeRelease(current);
    if (matches) return YES;
    NSDictionary *options = @{(__bridge NSString *)kCGDisplayShowDuplicateLowResolutionModes:@YES};
    NSArray *modes = CFBridgingRelease(CGDisplayCopyAllDisplayModes(target, (__bridge CFDictionaryRef)options));
    for (id entry in modes) {
        CGDisplayModeRef mode = (__bridge CGDisplayModeRef)entry;
        if (CGDisplayModeGetWidth(mode) == logicalWidth && CGDisplayModeGetHeight(mode) == logicalHeight &&
            CGDisplayModeGetPixelWidth(mode) == w && CGDisplayModeGetPixelHeight(mode) == h) {
            // The mode must outlive the short-lived selector process.
            CGDisplayConfigRef config;
            if (CGBeginDisplayConfiguration(&config) == kCGErrorSuccess) {
                if (CGConfigureDisplayWithDisplayMode(config,target,mode,NULL) == kCGErrorSuccess)
                    CGCompleteDisplayConfiguration(config,kCGConfigureForSession);
                else
                    CGCancelDisplayConfiguration(config);
            }
            break;
        }
    }
    // Refresh SCShareableContent after switching modes.
    return NO;
}

int selectDisplayMode(unsigned int target, int width, int height, int retina) {
    @autoreleasepool {
        if (!CGDisplayIsActive(target) || CGDisplayIsInMirrorSet(target) ||
            CGDisplayVendorNumber(target) != 0x5253 ||
            (CGDisplayModelNumber(target) != 0x101 && CGDisplayModelNumber(target) != 0x102)) return 0;
        wantsRetina = retina;
        for (int i=0; i<10; i++) {
            if (ensureMode(target,width,height)) return 1;
            [NSThread sleepForTimeInterval:0.1];
        }
        return 0;
    }
}

static void startStream(int width, int height, int attempts) {
    [SCShareableContent getShareableContentExcludingDesktopWindows:NO onScreenWindowsOnly:YES
        completionHandler:^(SCShareableContent *content, NSError *error) {
        dispatch_async(dispatch_get_main_queue(), ^{
            if (error) {
                NSLog(@"Screen Recording access failed: %@", error);
                exit(1);
            }
            CGDirectDisplayID target = monitor.displayID;
            SCDisplay *display = nil;
            for (SCDisplay *candidate in content.displays) {
                if (candidate.displayID == target) display = candidate;
            }
            int scale = wantsRetina ? 2 : 1;
            // Only the initial mode needs selecting here. After a resize the
            // selector has already checked both pixel and point dimensions.
            if (!display || !CGDisplayIsActive(target) || CGDisplayIsInMirrorSet(target) ||
                (!output && !ensureMode(target,monitorWidth,monitorHeight))) {
                if (attempts == 0) {
                    NSLog(@"No extended display for ID %u", target);
                    exit(1);
                }
                dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 300 * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{
                    startStream(width, height, attempts - 1);
                });
                return;
            }
            dispatch_sync(videoQueue, ^{
                streamBounds = display.frame;
                streamBounds.size = CGSizeMake(monitorWidth/scale,monitorHeight/scale);
            });
            SCContentFilter *filter = [[SCContentFilter alloc] initWithDisplay:display excludingWindows:@[]];
            SCStreamConfiguration *config = [SCStreamConfiguration new];
            config.width = width;
            config.height = height;
            // The virtual display itself refreshes at 60 Hz. A second 60 Hz
            // throttle can reject slightly early frames on alternating refreshes.
            config.minimumFrameInterval = kCMTimeZero;
            config.showsCursor = NO;
            config.queueDepth = 3;
            config.pixelFormat = kCVPixelFormatType_32BGRA;
            if (enableRegions) config.colorSpaceName = kCGColorSpaceSRGB;
            output = [Output new];
            output.width = width;
            output.height = height;

            captureStream = [[SCStream alloc] initWithFilter:filter configuration:config delegate:output];

            NSError *failure;
            if (![captureStream addStreamOutput:output type:SCStreamOutputTypeScreen sampleHandlerQueue:videoQueue error:&failure]) {
                NSLog(@"Could not attach output: %@", failure);
                exit(1);
            }
            [captureStream startCaptureWithCompletionHandler:^(NSError *reason) {
                if (reason) {
                    NSLog(@"Could not start capture: %@", reason);
                    exit(1);
                }
                dispatch_async(dispatch_get_main_queue(), ^{ streamReady(); });
            }];
        });
    }];
}

int runDisplay(int slot, int width, int height, int demo, int kbps, int maxEdge, int hevc) {
    useHEVC = hevc;
    @autoreleasepool {
        enableRegions = [NSProcessInfo.processInfo.environment[@"REMOTE_SCREEN_REGIONS"] isEqual:@"1"];
        enableDetail = getenv("REMOTE_SCREEN_DETAIL") != NULL;
        videoQueue = dispatch_queue_create("remote-screen.encode", DISPATCH_QUEUE_SERIAL);
        videoWidth = width;
        videoHeight = height;
        if (enableRegions) resetRegions(width,height);
        createEncoder(width,height,kbps);
        if (demo == 1) {
            patternSlot = slot;
            testPattern(slot,width,height);
            dispatch_main();
        }
        if (!CGPreflightScreenCaptureAccess() && !CGRequestScreenCaptureAccess()) {
            NSLog(@"Screen Recording permission required");
            return 1;
        }
        if (!createMonitor(slot, width, height, demo == 2, maxEdge)) {
            NSLog(@"Virtual display creation failed");
            return 1;
        }
        transitioning = YES;
        startStream(width, height, 15);
        schedule(videoQueue,120,^{ pollDisplay(videoWidth,videoHeight); });
        CFRunLoopRun();
        return 0;
    }
}
