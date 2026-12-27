---
paths:
  - "**/*{Sensor,Position,Location,Compass,Wifi}*.kt"
---
<!-- stacks/android/modules/sensors-position.md · motion and position sensors, Wi-Fi scans, a position on screen (opt-in) -->

# Sensors and position

**Use when:** the app reads motion or position sensors, scans Wi-Fi or shows where somebody is.

`(policy)` marks a rule that rests on a project decision, not on an official doc. Location permission: `android-permissions.md`; domain time from an injected clock: KT-15 in `android-kotlin.md`.

## What a value is worth

- **AND-20** A sensor may be missing (`getDefaultSensor` returns null), silent, or unreliable (`SENSOR_STATUS_UNRELIABLE`): each source has a time after which its last value no longer counts, and the screen then says that it does not know. *prevents* an invented direction. *(test: a fake sensor that never sends)*
- **AND-21** The age of a measurement comes from its own time (`SensorEvent.timestamp`, `Location.getElapsedRealtimeNanos()`), compared with `SystemClock.elapsedRealtimeNanos()`; never from the moment it arrived, and never from `Location.getTime()`. *prevents* late or batched events that count as new.
- **AND-22** `(policy)` A position that is stored, restored or handed to another app keeps the time it was measured, its accuracy and its source; restoring never sets the time to now. Elapsed time starts again at each boot, so a stored one carries the wall clock too. *prevents* an old position that counts as fresh. *(test: store, move the clock, restore; the age has grown)*
- **AND-24** `Location.getAccuracy()` is a radius that holds the true place in 68 % of cases. An action that needs certainty (a floor, a room, "you have arrived") says how it uses the radius; nothing shows a point without it. *(review)*

## Reading

- **AND-23** Listeners are registered while a started screen or a foreground service needs them and unregistered when it stops; the system does not stop a sensor when the screen goes off, and from Android 9 an app in the background gets no sensor events. After a pause AND-20 decides what still counts.
- **AND-25** A direction from the gyroscope drifts and the game rotation vector does not point north: correct both against an absolute source. *(test: a drift over minutes, not a still sensor)*
- **AND-26** From Android 9 an app in the foreground may scan Wi-Fi four times in two minutes. Check what `startScan()` returns and `EXTRA_RESULTS_UPDATED`: after a refused scan the results are the old ones.

## Recordings

- **AND-27** `(policy)` A recording of sensors or positions shows where a person was: it needs their yes, stays out of backups and never enters the repository; tests use made-up ones, and more than one, since one replayed walk proves one walk. *(review)*
