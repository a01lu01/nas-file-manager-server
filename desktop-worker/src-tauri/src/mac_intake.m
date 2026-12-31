#import <Foundation/Foundation.h>
#import <IOKit/ps/IOPowerSources.h>
#import <UserNotifications/UserNotifications.h>

int nfm_power(void) {
    CFTypeRef info = IOPSCopyPowerSourcesInfo();
    if (!info) return -1;
    CFStringRef source = IOPSGetProvidingPowerSourceType(info);
    int result = source && CFEqual(source, CFSTR("AC Power")) ? 1 :
                 source && CFEqual(source, CFSTR("Battery Power")) ? 0 : -1;
    CFRelease(info);
    return result;
}

extern void nfm_offer_reply(const char *, int);

@interface NFMOfferDelegate : NSObject <UNUserNotificationCenterDelegate>
@end
@implementation NFMOfferDelegate
- (void)userNotificationCenter:(UNUserNotificationCenter *)center
 didReceiveNotificationResponse:(UNNotificationResponse *)response
          withCompletionHandler:(void (^)(void))finished {
    NSString *action = response.actionIdentifier;
    if ([action isEqualToString:@"accept"] || [action isEqualToString:@"skip"]) {
        NSString *token = response.notification.request.content.userInfo[@"offer"];
        if (token) nfm_offer_reply(token.UTF8String, [action isEqualToString:@"accept"]);
    }
    finished();
}
@end

// Only one notification is active. A permission dialog may outlive its job.
void nfm_offer(const char *key, const char *title, const char *body, const char *yes, const char *no) {
    @autoreleasepool {
        if (![NSBundle.mainBundle.bundleIdentifier isEqualToString:@"com.nfm.media.worker"]) return;
        NSString *token = @(key);
        NSString *heading = @(title), *summary = @(body), *accept = @(yes), *skip = @(no);
        dispatch_async(dispatch_get_main_queue(), ^{
            static NFMOfferDelegate *delegate;
            static NSString *current;
            UNUserNotificationCenter *center = UNUserNotificationCenter.currentNotificationCenter;
            current = token;
            [center removePendingNotificationRequestsWithIdentifiers:@[@"intake"]];
            [center removeDeliveredNotificationsWithIdentifiers:@[@"intake"]];
            if (!token.length) return;
            if (!delegate) delegate = [NFMOfferDelegate new];
            center.delegate = delegate;
            UNNotificationAction *a = [UNNotificationAction actionWithIdentifier:@"accept" title:accept options:UNNotificationActionOptionAuthenticationRequired];
            UNNotificationAction *b = [UNNotificationAction actionWithIdentifier:@"skip" title:skip options:UNNotificationActionOptionNone];
            UNNotificationCategory *cat = [UNNotificationCategory categoryWithIdentifier:@"nfm.job" actions:@[a,b] intentIdentifiers:@[] options:UNNotificationCategoryOptionNone];
            [center setNotificationCategories:[NSSet setWithObject:cat]];
            [center requestAuthorizationWithOptions:UNAuthorizationOptionAlert completionHandler:^(BOOL granted, NSError *error) {
                if (!granted || error) return;
                dispatch_async(dispatch_get_main_queue(), ^{
                    if (![current isEqualToString:token]) return;
                    UNMutableNotificationContent *content = [UNMutableNotificationContent new];
                    content.title = heading;
                    content.body = summary;
                    content.userInfo = @{@"offer":token};
                    content.categoryIdentifier = @"nfm.job";
                    [center addNotificationRequest:[UNNotificationRequest requestWithIdentifier:@"intake" content:content trigger:nil] withCompletionHandler:nil];
                });
            }];
        });
    }
}
