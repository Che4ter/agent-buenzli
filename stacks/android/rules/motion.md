---
paths:
  - "**/src/{main,*Main}/**/designsystem/**/*.kt"
  - "**/designsystem/src/{main,*Main}/**/*.kt"
  - "**/theme/**"
  - "**/navigation/**"
  - "**/*Animation*.kt"
  - "**/*Transition*.kt"
---
<!-- stacks/android/rules/motion.md · loads on the design system and theme, navigation, and animation and transition code -->

# Motion and animation

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. Most motion is free: Material 3 components read their springs from the theme's `MotionScheme`.

## Theme and specs

- **ANDUI-46** Pick the animation API from Google's decision tree: `AnimatedVisibility` to show or hide, `AnimatedContent` or `Crossfade` to swap content, `animate*AsState` for one value, `updateTransition` for several values from one state, `Animatable` for gesture-driven values, `Modifier.animateItem()` for lazy-list changes, `PullToRefreshBox` for refresh.
- **ANDUI-47** Own animations take specs from `MaterialTheme.motionScheme`: `defaultSpatialSpec()` for anything that moves or changes size or shape, `defaultEffectsSpec()` for colour and alpha; no hand-made `tween(…)` or `spring(…)` outside the design system. *(check: structure test NoRawAnimationSpecInUi)*
- **ANDUI-48** `(policy)` Set the motion scheme explicitly at the theme root: `MaterialExpressiveTheme(motionScheme = MotionScheme.expressive(), …)`; use `MotionScheme.standard()` where the app is utilitarian. These APIs are stable from material3 1.5.0; on 1.4.x they are `@ExperimentalMaterial3ExpressiveApi`: opt in once in the design-system module (`@OptIn` on the theme file, or `optIn` in its build), never per call site. *prevents* a silent change when the library default moves.
- **ANDUI-49** `(policy)` Prefer `AnimatedVisibility` for content that appears and disappears (it leaves composition, so screen readers do not read a hidden item) over animating alpha.
- **ANDUI-50** Retired: merged into ANDUI-29; see ANDUI-29.

## Navigation and back

- **ANDUI-51** Navigation transitions are set on `NavDisplay` (`transitionSpec`, `popTransitionSpec`, `predictivePopTransitionSpec`) or as per-entry metadata, never hand-animated per screen.
- **ANDUI-52** `(policy)` Pushed screens keep the Navigation 3 default transitions; peer top-level destinations switch with a short fade (effects spec), not a slide. *prevents* a slide that implies depth between peers.
- **ANDUI-53** Do not wrap `ModalBottomSheet` dismissal in a custom back handler (ANDUI-59).

## Accessibility and testing

- **ANDA11Y-09** Respect reduced motion: add no own "animations off" setting, use no `delay`- or `Handler`-based animation (it ignores the system duration scale), and never make information depend on an animation finishing.
- **ANDUI-54** Screenshot tests capture steady state or run with a paused `mainClock`; an animation never makes a screenshot flaky, and no indeterminate or infinite animation is on screen in a shot. *(test: two runs of the screenshot tests give the same images)*

## Shared elements

- **ANDUI-55** Shared-element and container transforms use `SharedTransitionLayout` around `NavDisplay` with `LocalNavAnimatedContentScope`; `sharedBounds` for visually different content, `sharedElement` for identical content.
- **ANDUI-56** `(policy)` Shared elements live only on normal screens; dialogs and other overlay scenes render in their own window and cannot take part, so make the reveal a normal screen.
