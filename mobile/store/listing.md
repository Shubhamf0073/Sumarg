# Store listings and release runbook (M5.4; submission M9.5)

Draft text for Google Play and the App Store, the privacy answers both stores ask for, and the steps from a commit to
a build on testers' phones. Accounts come first (docs/15 §1 R1–R5). The privacy answers and the policy page
(`frontend/public/privacy.html` → `https://sumarg.previasoftwares.com/privacy.html`) wait for the lawyer review
(docs/09 L1) before M9.5. Change them only together with docs/07 §3.

## 1. Listing

| Field | Limit | Value |
|---|---|---|
| App name (both stores) | 30 | Sumarg: Campus & Bus Safety |
| Developer | — | Previa Softwares (organization accounts, docs/15 §2) |
| iOS subtitle | 30 | Live bus and boarding alerts |
| Play short description | 80 | Live bus tracking, boarding alerts and absences for schools, colleges & trusts. |
| iOS keywords | 100 | campus bus,school bus,bus tracker,college transport,boarding,attendance,live location,driver |
| Category | — | Play: Education · App Store: Education (secondary: Navigation) |
| Target audience | — | Adults: parents, students' families, and campus/school staff (Play target audience 18+) |
| Contains ads / in-app purchases | — | No / No (the school pays Previa; parents pay nothing in the app) |
| Privacy policy URL | — | https://sumarg.previasoftwares.com/privacy.html |
| Support URL | — | https://sumarg.previasoftwares.com/support.html |
| Marketing URL | — | https://sumarg.previasoftwares.com |
| Contact email | — | ops@previasoftwares.com (**to confirm**: docs/15 §0 lists no `support@` mailbox) |

### Full description (en)
```
Sumarg connects campus and school buses with families, drivers, attendants, and transport office staff. Welcoming
schools, colleges/universities, and multi-campus trusts running Rev R boarding units — your institution gives you
access.

For families & guardians
• See your child's or student's bus live on the map while the trip is running, with an ETA to your stop (where enabled)
• Get an instant notification when boarding and leaving the bus via tapless Rev R UHF
• See today's trip timeline and announcements from the transport or school office
• Report an absence so the bus doesn't wait
• Send stop-change and transport requests to the office
• English, Gujarati and Hindi

For students (colleges, universities & senior grades where enabled by the institution)
• Sign in with your institution code and registered student mobile number
• Show your live-ticking IST Digital Campus Bus Pass on boarding
• Check today's shuttle or bus status, route schedule and campus announcements
• Mark an upcoming absence when enabled by your institution (linked parents/guardians are notified automatically)

For drivers, attendants & transport staff
• Today's trips with a pre-trip safety check before the start
• The stop list with each student's status
• Mark a student by hand or scan their ID card QR when needed
• Incident reports with photos and urgent fleet alerts for transport office staff

Privacy first
Families see only their own linked students, and the bus only during a running trip. Location is used only during
trips. The app has no ads, analytics or tracking. Your school or institution decides about your data. Previa
Softwares handles it for your institution.
```

### Gujarati and Hindi (short description)
Draft: a native speaker must check these before M9.5, like the app's gu/hi strings (M5.2 follow-up).
- gu: `શાળા, કોલેજ અને કેમ્પસ ટ્રસ્ટની બસ લાઇવ, બોર્ડિંગ સૂચના અને ગેરહાજરી — પરિવાર અને બસ સ્ટાફ માટે.`
- hi: `स्कूल, कॉलेज और कैंपस ट्रस्ट की बस लाइव, बोर्डिंग सूचना और अनुपस्थिति — परिवार और बस स्टाफ के लिए।`

Full gu/hi descriptions: translate the English text above when the native-speaker review happens.

### Screenshots (shot list, demo school only — never real children)
Phones: Play 1080×1920 or larger; App Store 6.9" (1320×2868) and 6.5" (1284×2778). Use the demo school (docs/15 §8)
with `make sim` running:
1. Parent home: children with today's status
2. Live map with the bus and the ETA to the stop
3. Trip timeline: boarded / dropped
4. Notification list (boarded push)
5. Report absence
6. Driver: today's trips and safety check
7. Driver: stop list with the mark sheet
8. Student: live Digital Campus Bus Pass

## 2. Privacy answers (draft for M9.5, from docs/07 §3)

These describe what the app collects. The school is the data fiduciary and Previa is its processor. Neither store
has a field for that split, so the answers describe the app's behaviour.

### Google Play — Data safety
- Data encrypted in transit: **yes**. Users can request deletion: **yes, through their school** (`privacy.html` §7).
- Shared with third parties: **no** (FCM, Maps and the SMS provider are service providers, which Play excludes from
  "sharing").

| Data type | Collected | Purpose | Optional | Notes |
|---|---|---|---|---|
| Location — precise | yes | App functionality | yes | Crew only, only while a trip is running — including background when screen is locked (`ACCESS_BACKGROUND_LOCATION` + in-app prominent disclosure) solely to detect return to the campus to end the trip automatically; never shown on a live map, never collected for parents, students or office staff |
| Personal info — name | yes | App functionality, account management | no | parent, student (where enabled by institution), crew, office staff |
| Personal info — phone number | yes | Account management (OTP / PIN / password sign-in) | no | parent, student (where enabled by institution), crew, office staff |
| Photos | yes | App functionality | yes | crew incident photos (Rev R takes no child boarding photos) |
| App activity — other user-generated content | yes | App functionality | yes | absences, requests, incidents |
| Device or other IDs | yes | App functionality (push) | no | FCM token; crew/staff phone binding |
| Analytics, crash logs, advertising ID | **no** | — | — | no SDKs (docs/02 A30) |

### Google Play — Background Location Declaration (`ACCESS_BACKGROUND_LOCATION`, M8R.30)
- **Feature**: Automatic school-bus trip completion when the bus returns to the school campus while the driver's phone is locked in their pocket.
- **Who**: Authenticated bus crew (driver / attendant) only — parents, students, and transport office staff are never prompted and never run background location.
- **Prominent Disclosure**: Shown in-app in `en`/`gu`/`hi` before requesting location permission, explaining background collection during a running trip only; declining `"Allow all the time"` never blocks starting a trip or taking attendance.
- **Stop Guarantee**: Foreground service and background location updates stop automatically as soon as the trip ends, the server answers `409 trip_not_started`, or the user signs out.

### Apple — App privacy ("nutrition" labels)
- Tracking: **no** (no data is linked to third-party data for ads, and no data broker sharing). No ATT prompt.
- Data linked to the user, used for **App Functionality** only: Contact Info (name, phone number), Location (precise,
  crew only while a trip is running, with `Always` background support for locked-screen campus-return trip end;
  `UIBackgroundModes: ["location"]`), User Content (photos, other user content), Identifiers (device ID: push token).
- Not collected: Health, Financial, Browsing/Search History, Purchases, Diagnostics, Usage Data.

## 3. Release runbook

### One-time setup (human, after docs/15 R2–R5)
1. `npm i -g eas-cli` on the release machine (a global CLI tool, not a project dependency), `eas login` with the
   `previasoftwares-in` organization account. In `mobile/`, `eas init` links the project (writes
   `extra.eas.projectId` into `app.json`; commit that).
2. EAS environment variables, environment **production**, visibility as given (docs/15 §3):

   | Name | Type | Visibility | Value |
   |---|---|---|---|
   | `GOOGLE_SERVICES_JSON` | file | secret | `google-services.json` of Firebase `previa-sumarg` |
   | `GOOGLE_SERVICE_INFO_PLIST` | file | secret | `GoogleService-Info.plist` of Firebase `previa-sumarg` |
   | `ANDROID_MAPS_API_KEY` | string | sensitive | Maps SDK for Android key (package + SHA-1 restricted) |
   | `IOS_MAPS_API_KEY` | string | sensitive | Maps SDK for iOS key (bundle id restricted) |

   `eas env:create --environment production --name GOOGLE_SERVICES_JSON --type file --value ./google-services.json --visibility secret`
   (and the same for the others). Preview builds use the same environment: there is one server, and its FCM
   project must match the app's tokens.
3. Credentials: let EAS create the Android upload key and the iOS distribution certificate and profiles
   (`eas credentials`). Add the Play service-account key for submissions (docs/15 §2) and an App Store Connect API
   key under the same command. Then add the EAS upload key's and the Play app-signing key's SHA-1s to the Firebase
   Android app and the Android Maps key (docs/15 §4).
4. Play Console: create the app, finish the Data safety, content rating and target audience forms, and upload the
   first AAB **by hand** to the internal testing track (Play refuses API uploads until one exists). App Store
   Connect: create the app record (bundle id `com.previasoftwares.sumarg`).
5. **Export compliance — human decision, not set in `app.json`:** Apple asks on each build whether the app uses
   non-exempt encryption. The app itself uses only HTTPS/TLS and the OS keychain. Once Previa confirms that answer,
   it can be recorded once as `ios.infoPlist.ITSAppUsesNonExemptEncryption: false`. Until then, answer in App Store
   Connect per build.

### Every release
```
cd mobile
eas build --profile preview --platform all       # internal: APK + ad-hoc iOS (register testers' iPhones: eas device:create)
eas build --profile staging --platform android   # viewers' demo APK against staging, no push (docs/06 §10)
eas build --profile production --platform all    # AAB + IPA; build numbers bump on EAS (appVersionSource remote)
eas submit --profile production --platform android --latest   # → Play internal testing, as a draft release
eas submit --profile production --platform ios --latest       # → TestFlight
```
Bump `version` in `app.json` for a store release. There are no OTA updates yet (`expo-updates` is not installed;
docs/06 §5 allows them later for UI fixes only).

### First-build device checks (carried from M5.3; tick in docs/08 when done)
- [ ] iOS build succeeds with Firebase 26 + static frameworks next to react-native-maps' Google Maps pods
- [ ] Android shows the `trip`, `alerts` and `sos` notification channels
- [ ] iOS registers an FCM token that the sender accepts (not marked invalid in `push_tokens`)
- [ ] A trip push arrives with the app in the foreground (banner, no sound) and in the background, on both platforms
- [ ] Tapping a push opens the right screen: app in the background **and** closed (iOS payload, Android
      `remoteMessage.data`, `content.data`), with Firebase messaging installed
- [ ] Map renders on both platforms (the Maps keys are applied)
- [ ] Crew: QR scan, the ≤ 64 KB photo capture and the multipart incident upload work on real phones (M5.2 follow-up)
