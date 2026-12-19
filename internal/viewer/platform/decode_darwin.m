//go:build darwin && cgo && !gstviewer

#import <Foundation/Foundation.h>
#import <VideoToolbox/VideoToolbox.h>

typedef struct {
    VTDecompressionSessionRef session;
    CMVideoFormatDescriptionRef format;
    BOOL software, hardware, hevc;
} Decoder;

typedef struct {
    CVPixelBufferRef image;
    OSStatus status;
} Result;

void *newDecoder(int software) {
    Decoder *d = calloc(1, sizeof(Decoder));
    if (d)
        d->software = software;
    return d;
}
static void reset(Decoder *d) {
    if (d->session) {
        VTDecompressionSessionInvalidate(d->session);
        CFRelease(d->session);
        d->session = NULL;
    }
    if (d->format) {
        CFRelease(d->format);
        d->format = NULL;
    }
}
int supportsHEVC(void *ptr) {
    Decoder *d = ptr;
    return d && !d->software && VTIsHardwareDecodeSupported(kCMVideoCodecType_HEVC);
}
void selectHEVC(void *ptr, int enable) {
    Decoder *d = ptr;
    if (d && d->hevc != enable) {
        reset(d);
        d->hevc = enable;
    }
}
void closeDecoder(void *ptr) {
    if (ptr) {
        reset(ptr);
        free(ptr);
    }
}
void releaseSurface(void *ptr) { CVPixelBufferRelease(ptr); }

static void decoded(void *ctx, void *ref, OSStatus status, VTDecodeInfoFlags flags, CVImageBufferRef image,
                    CMTime pts, CMTime duration) {
    Result *r = ref;
    r->status = status;
    if (image && !status)
        r->image = CVPixelBufferRetain(image);
}

static OSStatus configure(Decoder *d, const uint8_t **params, size_t *lengths) {
    CMVideoFormatDescriptionRef f = NULL;
    OSStatus err = d->hevc
        ? CMVideoFormatDescriptionCreateFromHEVCParameterSets(NULL, 3, params, lengths, 4, NULL, &f)
        : CMVideoFormatDescriptionCreateFromH264ParameterSets(NULL, 2, params, lengths, 4, &f);
    if (err)
        return err;
    if (d->session && CMFormatDescriptionEqual(f, d->format)) {
        CFRelease(f);
        return 0;
    }
    CMVideoDimensions dim = CMVideoFormatDescriptionGetDimensions(f);
    if (dim.width <= 0 || dim.height <= 0 || (int64_t)dim.width * dim.height > 16777216) {
        CFRelease(f);
        return -1;
    }
    reset(d);
    d->format = f;
    NSDictionary *spec = d->hevc
        ? @{(__bridge NSString *)kVTVideoDecoderSpecification_RequireHardwareAcceleratedVideoDecoder : @YES}
        : @{(__bridge NSString *)kVTVideoDecoderSpecification_EnableHardwareAcceleratedVideoDecoder : @(!d->software)};
    NSDictionary *attrs = @{
        (__bridge NSString *)kCVPixelBufferPixelFormatTypeKey : @(kCVPixelFormatType_32BGRA),
        (__bridge NSString *)kCVPixelBufferIOSurfacePropertiesKey : @{},
        (__bridge NSString *)kCVPixelBufferMetalCompatibilityKey : @YES
    };
    VTDecompressionOutputCallbackRecord callback = {decoded, NULL};
    err = VTDecompressionSessionCreate(NULL, f, (__bridge CFDictionaryRef)spec,
                                       (__bridge CFDictionaryRef)attrs, &callback, &d->session);
    if (err) {
        reset(d);
        return err;
    }
    VTSessionSetProperty(d->session, kVTDecompressionPropertyKey_RealTime, kCFBooleanTrue);
    CFTypeRef active = NULL;
    VTSessionCopyProperty(d->session, kVTDecompressionPropertyKey_UsingHardwareAcceleratedVideoDecoder, NULL,
                          &active);
    d->hardware = active && CFEqual(active, kCFBooleanTrue);
    if (active)
        CFRelease(active);
    return 0;
}

// Pion always emits four-byte Annex B start codes. VideoToolbox accepts
// big-endian lengths. The input is owned exclusively by the decode worker.
int decodeFrame(void *ptr, void *data, int length, void **out, int *w, int *h, int *hw) {
    @autoreleasepool {
        Decoder *d = ptr;
        if (!d || length < 5)
            return -1;
        uint8_t *bytes = data;
        const uint8_t *params[3] = {0};
        size_t lengths[3] = {0};
        int first = -1;
        for (int offset = 0; offset < length;) {
            if (length - offset < 5 || memcmp(bytes + offset, "\0\0\0\1", 4) != 0)
                return -1;
            int begin = offset + 4, end = begin + 1;
            while (end + 4 <= length && memcmp(bytes + end, "\0\0\0\1", 4) != 0)
                end++;
            if (end + 4 > length)
                end = length;
            if (d->hevc && end - begin < 3) return -1;
            int type = d->hevc ? (bytes[begin] >> 1) & 63 : bytes[begin] & 31;
            int index = type - (d->hevc ? 32 : 7); // VPS/SPS/PPS or SPS/PPS
            if (index >= 0 && index < (d->hevc ? 3 : 2)) {
                params[index] = bytes + begin;
                lengths[index] = end - begin;
            } else if (first < 0 && (d->hevc ? type <= 31 : type == 1 || type == 5)) {
                first = offset;
            }
            uint32_t size = CFSwapInt32HostToBig(end - begin);
            memcpy(bytes + offset, &size, 4);
            offset = end;
        }
        if (params[0] && params[1] && (!d->hevc || params[2])) {
            OSStatus err = configure(d, params, lengths);
            if (err)
                return err;
        }
        if (first < 0)
            return 0;
        if (!d->session)
            return -1;
        CMBlockBufferRef block = NULL;
        CMSampleBufferRef sample = NULL;
        size_t len = length - first;
        OSStatus err =
            CMBlockBufferCreateWithMemoryBlock(NULL, NULL, len, kCFAllocatorDefault, NULL, 0, len, 0, &block);
        if (!err)
            err = CMBlockBufferReplaceDataBytes(bytes + first, block, 0, len);
        if (!err)
            err = CMSampleBufferCreateReady(NULL, block, d->format, 1, 0, NULL, 1, &len, &sample);
        Result result = {0};
        // Flags zero keeps the callback synchronous. Decode runs off the UI thread.
        if (!err)
            err = VTDecompressionSessionDecodeFrame(d->session, sample, 0, &result, NULL);
        if (sample)
            CFRelease(sample);
        if (block)
            CFRelease(block);
        if (err || result.status) {
            CVPixelBufferRelease(result.image);
            reset(d);
            return err ?: result.status;
        }
        if (result.image) {
            *out = result.image;
            *w = (int)CVPixelBufferGetWidth(result.image);
            *h = (int)CVPixelBufferGetHeight(result.image);
            *hw = d->hardware;
        }
        return 0;
    }
}
