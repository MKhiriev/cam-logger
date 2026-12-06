//go:build ios

#import <Foundation/Foundation.h>
#import <CoreLocation/CoreLocation.h>
#import <UIKit/UIKit.h>
#import <AVFoundation/AVFoundation.h>
#import "_cgo_export.h"

@interface CamLocationDelegate : NSObject <CLLocationManagerDelegate, AVSpeechSynthesizerDelegate>
@property (strong, nonatomic) CLLocationManager *manager;
@property (strong, nonatomic) AVSpeechSynthesizer *speechSynth;
@property (assign, nonatomic) BOOL driverMode;
@end

@implementation CamLocationDelegate

- (instancetype)init {
    self = [super init];
    if (self) {
        _manager = [[CLLocationManager alloc] init];
        _manager.delegate = self;
        _manager.desiredAccuracy = kCLLocationAccuracyBest;
        _manager.distanceFilter = kCLDistanceFilterNone;
        _manager.headingFilter = 1.0;
        // Phone is held upright/tilted in portrait YZ plane pointing along camera view direction.
        _manager.headingOrientation = CLDeviceOrientationPortrait;

        _speechSynth = [[AVSpeechSynthesizer alloc] init];
        _speechSynth.delegate = self;
        _driverMode = NO;
    }
    return self;
}

- (void)start {
    CLAuthorizationStatus status = [self currentAuthStatus];
    goOnAuthUpdate((int)status);

    if (status == kCLAuthorizationStatusNotDetermined) {
        [self.manager requestWhenInUseAuthorization];
    }

    [self.manager startUpdatingLocation];

    if ([CLLocationManager headingAvailable]) {
        goOnHeadingUpdate(-1.0, -1.0, -1.0, 1);
        [self.manager startUpdatingHeading];
    } else {
        goOnHeadingUpdate(-1.0, -1.0, -1.0, 0);
    }
}

- (void)stop {
    [self.manager stopUpdatingHeading];
    [self.manager stopUpdatingLocation];
}

- (void)setDriverModeEnabled:(BOOL)enabled {
    self.driverMode = enabled;
    if (enabled) {
        CLAuthorizationStatus status = [self currentAuthStatus];
        if (status == kCLAuthorizationStatusNotDetermined || status == kCLAuthorizationStatusAuthorizedWhenInUse) {
            [self.manager requestAlwaysAuthorization];
        }
        self.manager.desiredAccuracy = kCLLocationAccuracyBestForNavigation;
        self.manager.allowsBackgroundLocationUpdates = YES;
        self.manager.pausesLocationUpdatesAutomatically = NO;
        if (@available(iOS 11.0, *)) {
            self.manager.showsBackgroundLocationIndicator = YES;
        }
        [self configureAudioSessionForSpeech:NO];
    } else {
        self.manager.desiredAccuracy = kCLLocationAccuracyBest;
        self.manager.allowsBackgroundLocationUpdates = NO;
        self.manager.pausesLocationUpdatesAutomatically = YES;
    }
}

- (void)configureAudioSessionForSpeech:(BOOL)activate {
    AVAudioSession *session = [AVAudioSession sharedInstance];
    NSError *err = nil;
    [session setCategory:AVAudioSessionCategoryPlayback
             withOptions:AVAudioSessionCategoryOptionDuckOthers
                   error:&err];
    if (activate) {
        [session setActive:YES error:&err];
    }
}

- (void)speakRussian:(NSString *)text {
    if (!text || text.length == 0) {
        return;
    }
    [self configureAudioSessionForSpeech:YES];

    AVSpeechUtterance *utterance = [[AVSpeechUtterance alloc] initWithString:text];
    AVSpeechSynthesisVoice *voice = [AVSpeechSynthesisVoice voiceWithLanguage:@"ru-RU"];
    if (voice) {
        utterance.voice = voice;
    }
    utterance.rate = AVSpeechUtteranceDefaultSpeechRate;
    utterance.volume = 1.0;

    if (self.speechSynth.isSpeaking) {
        [self.speechSynth stopSpeakingAtBoundary:AVSpeechBoundaryWord];
    }
    [self.speechSynth speakUtterance:utterance];
}

- (void)speechSynthesizer:(AVSpeechSynthesizer *)synthesizer didFinishSpeechUtterance:(AVSpeechUtterance *)utterance {
    if (!synthesizer.isSpeaking) {
        NSError *err = nil;
        [[AVAudioSession sharedInstance] setActive:NO
                                       withOptions:AVAudioSessionSetActiveOptionNotifyOthersOnDeactivation
                                             error:&err];
    }
}

- (void)speechSynthesizer:(AVSpeechSynthesizer *)synthesizer didCancelSpeechUtterance:(AVSpeechUtterance *)utterance {
    if (!synthesizer.isSpeaking) {
        NSError *err = nil;
        [[AVAudioSession sharedInstance] setActive:NO
                                       withOptions:AVAudioSessionSetActiveOptionNotifyOthersOnDeactivation
                                             error:&err];
    }
}

- (CLAuthorizationStatus)currentAuthStatus {
    if (@available(iOS 14.0, *)) {
        return self.manager.authorizationStatus;
    }
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
    return [CLLocationManager authorizationStatus];
#pragma clang diagnostic pop
}

- (void)locationManagerDidChangeAuthorization:(CLLocationManager *)manager {
    CLAuthorizationStatus status = [self currentAuthStatus];
    goOnAuthUpdate((int)status);
    if (status == kCLAuthorizationStatusAuthorizedWhenInUse || status == kCLAuthorizationStatusAuthorizedAlways) {
        [self.manager startUpdatingLocation];
        if ([CLLocationManager headingAvailable]) {
            [self.manager startUpdatingHeading];
        }
    }
}

- (void)locationManager:(CLLocationManager *)manager didUpdateLocations:(NSArray<CLLocation *> *)locations {
    CLLocation *loc = [locations lastObject];
    if (!loc || loc.horizontalAccuracy < 0) {
        return;
    }
    goOnLocationUpdate(
        loc.coordinate.latitude,
        loc.coordinate.longitude,
        loc.horizontalAccuracy,
        loc.course
    );
}

- (void)locationManager:(CLLocationManager *)manager didUpdateHeading:(CLHeading *)newHeading {
    if (!newHeading) {
        return;
    }
    goOnHeadingUpdate(
        newHeading.trueHeading,
        newHeading.magneticHeading,
        newHeading.headingAccuracy,
        1
    );
}

- (BOOL)locationManagerShouldDisplayHeadingCalibration:(CLLocationManager *)manager {
    return YES;
}

- (void)locationManager:(CLLocationManager *)manager didFailWithError:(NSError *)error {
    if (!error) {
        return;
    }
    if (error.domain == kCLErrorDomain && error.code == kCLErrorLocationUnknown) {
        return;
    }
    const char *msg = [[error localizedDescription] UTF8String];
    if (msg) {
        goOnLocationError((char *)msg);
    }
}

@end

static CamLocationDelegate *gCamDelegate = nil;

void camStartSensors(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (!gCamDelegate) {
            gCamDelegate = [[CamLocationDelegate alloc] init];
        }
        [gCamDelegate start];
    });
}

void camStopSensors(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (gCamDelegate) {
            [gCamDelegate stop];
        }
    });
}

void camTriggerHaptic(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        UIImpactFeedbackGenerator *gen = [[UIImpactFeedbackGenerator alloc] initWithStyle:UIImpactFeedbackStyleMedium];
        [gen prepare];
        [gen impactOccurred];
    });
}

void camSetDriverMode(int enabled) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (!gCamDelegate) {
            gCamDelegate = [[CamLocationDelegate alloc] init];
        }
        [gCamDelegate setDriverModeEnabled:(enabled != 0)];
    });
}

void camSpeakAlert(const char *textUtf8) {
    if (!textUtf8) {
        return;
    }
    // Copy to NSString synchronously before Go frees the temporary C buffer.
    NSString *text = [NSString stringWithUTF8String:textUtf8];
    if (!text) {
        return;
    }
    dispatch_async(dispatch_get_main_queue(), ^{
        if (!gCamDelegate) {
            gCamDelegate = [[CamLocationDelegate alloc] init];
        }
        [gCamDelegate speakRussian:text];
    });
}
