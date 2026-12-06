//go:build darwin && cgo && cardbot_native

package detect

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework DiskArbitration -framework CoreFoundation -framework IOKit

#include <DiskArbitration/DiskArbitration.h>
#include <CoreFoundation/CoreFoundation.h>
#include <IOKit/IOKitLib.h>
#include <stdlib.h>

extern void diskAppearedCallback(DADiskRef disk, void *context);
extern void diskDisappearedCallback(DADiskRef disk, void *context);

static char* getDiskPath(DADiskRef disk) {
    CFDictionaryRef desc = DADiskCopyDescription(disk);
    if (desc == NULL) return NULL;

    CFURLRef url = CFDictionaryGetValue(desc, kDADiskDescriptionVolumePathKey);
    if (url == NULL) {
        CFRelease(desc);
        return NULL;
    }

    UInt8 path[PATH_MAX];
    if (!CFURLGetFileSystemRepresentation(url, true, path, sizeof(path))) {
        CFRelease(desc);
        return NULL;
    }

    CFRelease(desc);
    return strdup((char*)path);
}

static char* getVolumeName(DADiskRef disk) {
    CFDictionaryRef desc = DADiskCopyDescription(disk);
    if (desc == NULL) return NULL;

    CFStringRef name = CFDictionaryGetValue(desc, kDADiskDescriptionVolumeNameKey);
    char* result = NULL;
    if (name != NULL) {
		CFIndex len = CFStringGetMaximumSizeForEncoding(CFStringGetLength(name), kCFStringEncodingUTF8) + 1;
		result = calloc(1, len);
		if (result != NULL) {
			if (!CFStringGetCString(name, result, len, kCFStringEncodingUTF8)) {
				free(result);
				result = NULL;
			}
        }
    }
    CFRelease(desc);
    return result;
}

static void registerCallbacks(DASessionRef session) {
    DARegisterDiskAppearedCallback(session, NULL, diskAppearedCallback, NULL);
    DARegisterDiskDisappearedCallback(session, NULL, diskDisappearedCallback, NULL);
}

static void scheduleOnRunLoop(DASessionRef session, CFRunLoopRef runLoop) {
    DASessionScheduleWithRunLoop(session, runLoop, kCFRunLoopDefaultMode);
}
*/
import "C"
import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
	"unsafe"
)

var (
	// DiskArbitration registers the C callbacks above with a nil context.
	// Route them to the one active Go detector; Start rejects a second one.
	globalDetector *Detector
	detectorMu     sync.Mutex
)

// Detector monitors for memory card insertion/removal using native macOS APIs.
type Detector struct {
	session C.DASessionRef
	runLoop C.CFRunLoopRef
	stream  *cardStream
	mu      sync.RWMutex
	started bool
	wg      sync.WaitGroup
}

// NewDetector creates a new card detector.
func NewDetector() *Detector {
	return &Detector{
		stream: newCardStream(),
	}
}

// Start begins monitoring for card insertion/removal.
func (d *Detector) Start() error {
	d.mu.RLock()
	started := d.started
	d.mu.RUnlock()
	if started {
		return fmt.Errorf("detector already started")
	}

	detectorMu.Lock()
	if globalDetector != nil {
		detectorMu.Unlock()
		return fmt.Errorf("another native detector is already active")
	}
	globalDetector = d
	detectorMu.Unlock()

	ready := make(chan error, 1)
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		// CFRunLoopGetCurrent is per OS thread. Keep session setup, running
		// the loop and unscheduling the callbacks on that same thread.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		session := C.DASessionCreate(C.kCFAllocatorDefault)
		if session == 0 {
			detectorMu.Lock()
			if globalDetector == d {
				globalDetector = nil
			}
			detectorMu.Unlock()
			ready <- fmt.Errorf("creating disk arbitration session")
			return
		}

		runLoop := C.CFRunLoopGetCurrent()
		C.registerCallbacks(session)
		C.scheduleOnRunLoop(session, runLoop)

		d.mu.Lock()
		select {
		case <-d.stream.stop:
			d.stream = newCardStream()
		default:
		}
		d.session = session
		d.runLoop = runLoop
		d.started = true
		d.mu.Unlock()

		ready <- nil

		// Scan volumes already mounted at startup; native callbacks handle future events.
		d.wg.Add(1)
		go func() { defer d.wg.Done(); d.scanExistingVolumes() }()
		C.CFRunLoopRun()
		C.DASessionUnscheduleFromRunLoop(session, runLoop, C.kCFRunLoopDefaultMode)
		C.CFRelease(C.CFTypeRef(session))
		d.mu.Lock()
		d.session = 0
		d.runLoop = 0
		d.mu.Unlock()
	}()

	return <-ready
}

// Stop halts card monitoring.
func (d *Detector) Stop() {
	d.mu.Lock()
	if !d.started {
		d.mu.Unlock()
		return
	}
	d.started = false
	close(d.stream.stop)
	runLoop := d.runLoop
	d.mu.Unlock()

	if runLoop != 0 {
		C.CFRunLoopStop(runLoop)
	}
	d.wg.Wait()

	detectorMu.Lock()
	globalDetector = nil
	detectorMu.Unlock()
}

// Events delivers both kinds of transition in observation order.
func (d *Detector) Events() <-chan Event {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.stream.events
}

// Eject fully ejects the volume at the given path (unmount + release hardware).
func (d *Detector) Eject(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, ejectTimeout)
	defer cancel()
	if err := runDeviceCommand(ctx, "diskutil", "eject", path); err != nil {
		return fmt.Errorf("failed to eject %s: %w", path, err)
	}
	return nil
}

// Remove removes a card from tracking (used after programmatic eject).
func (d *Detector) Remove(path string) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	d.stream.forget(path)
}

// scanExistingVolumes performs a one-time scan of already-mounted volumes at startup.
func (d *Detector) scanExistingVolumes() {
	select {
	case <-d.stream.stop:
		return
	case <-time.After(200 * time.Millisecond):
		d.scanVolumes()
	}
}

// deferredScan waits for a volume to finish mounting, then scans /Volumes.
// Called from a goroutine when DiskArbitration fires a disk-appeared event
// before the volume is mounted (path=nil). Retries a few times since the
// mount may take a moment after the hardware appears.
func (d *Detector) deferredScan() {
	for i := 0; i < 3; i++ {
		select {
		case <-d.stream.stop:
			return
		case <-time.After(time.Second):
		}
		if d.scanVolumes() {
			return
		}
	}
}

// scanVolumes scans /Volumes for new memory cards. Returns true if any new card was found.
func (d *Detector) scanVolumes() bool {
	found := false
	volumes, err := os.ReadDir("/Volumes")
	if err != nil {
		return false
	}

	for _, vol := range volumes {
		if !vol.IsDir() {
			continue
		}
		path := filepath.Join("/Volumes", vol.Name())

		if d.stream.tracked(path) {
			continue
		}

		if isMemoryCard(path) {
			card := buildCard(path, vol.Name())
			if card != nil && d.stream.observe(Event{Card: card}) {
				found = true
			}
		}
	}
	return found
}

//export diskAppearedCallback
func diskAppearedCallback(disk C.DADiskRef, context unsafe.Pointer) {
	detectorMu.Lock()
	d := globalDetector
	detectorMu.Unlock()

	if d == nil {
		return
	}

	cPath := C.getDiskPath(disk)
	if cPath == nil {
		// Disk appeared but volume isn't mounted yet (common after eject + re-insert).
		// Scan /Volumes from a goroutine once the mount completes.
		d.wg.Add(1)
		go func() { defer d.wg.Done(); d.deferredScan() }()
		return
	}
	path := C.GoString(cPath)
	C.free(unsafe.Pointer(cPath))

	if !isMemoryCard(path) {
		return
	}

	name := "Untitled"
	cName := C.getVolumeName(disk)
	if cName != nil {
		name = C.GoString(cName)
		C.free(unsafe.Pointer(cName))
	}

	card := buildCard(path, name)
	if card == nil {
		return
	}

	d.stream.observe(Event{Card: card})
}

//export diskDisappearedCallback
func diskDisappearedCallback(disk C.DADiskRef, context unsafe.Pointer) {
	detectorMu.Lock()
	d := globalDetector
	detectorMu.Unlock()

	if d == nil {
		return
	}

	cPath := C.getDiskPath(disk)
	if cPath == nil {
		return
	}
	path := C.GoString(cPath)
	C.free(unsafe.Pointer(cPath))

	d.stream.observe(Event{RemovedPath: path})
}
