import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';

import '../../common.dart';
import '../../consts.dart';
import '../../models/platform_model.dart';
import '../pages/server_page.dart' show PaddingCard;

/// One thing the device has to allow, in the order it is asked for.
class SetupStep {
  /// The name UnattendedSetup.kt knows the step by.
  final String id;
  final String title;
  final String why;
  const SetupStep(this.id, this.title, this.why);
}

const setupSteps = [
  SetupStep('notifications', 'Notifications',
      'Shows when somebody is connected to this device.'),
  SetupStep('battery', 'Run in the background',
      'Keeps the device reachable while it is not in use.'),
  SetupStep('overlay', 'Display over other apps',
      'Lets the app start again after the device restarts.'),
  SetupStep('accessibility', 'Accessibility',
      'Lets your support technician see the screen and tap for you.'),
];

/// What the card draws, worked out from what the device reports.
@immutable
class SetupStatus {
  final Map<String, bool> granted;

  /// Android 13 greys out the accessibility switch of an app installed from a
  /// file until it is allowed on the app info page.
  final bool restricted;

  /// What the switch is called in the accessibility settings.
  final String serviceName;

  const SetupStatus(
      {required this.granted, this.restricted = false, this.serviceName = ''});

  factory SetupStatus.fromMap(Map<dynamic, dynamic> map) => SetupStatus(
        granted: {for (final step in setupSteps) step.id: map[step.id] == true},
        restricted: map['restricted'] == true,
        serviceName: map['service_name']?.toString() ?? '',
      );

  bool get complete => granted.values.every((ok) => ok);

  @override
  bool operator ==(Object other) =>
      other is SetupStatus &&
      mapEquals(granted, other.granted) &&
      restricted == other.restricted &&
      serviceName == other.serviceName;

  @override
  int get hashCode =>
      Object.hash(Object.hashAll(granted.values), restricted, serviceName);
}

// OpenDeskViewer: setting a device up for unattended access.
//
// The settings pages used to open one after another by themselves, including
// when a remote session brought the app to the front, so the person holding the
// device was asked for things they had no reason to expect. Now nothing opens
// unless somebody taps it here.
class DeviceSetupCard extends StatefulWidget {
  const DeviceSetupCard({Key? key}) : super(key: key);

  /// Whether something is still missing. The rest of the page waits for it.
  static final pending = ValueNotifier<bool>(false);

  @override
  State<DeviceSetupCard> createState() => _DeviceSetupCardState();
}

class _DeviceSetupCardState extends State<DeviceSetupCard> {
  Timer? _timer;
  SetupStatus? _status;
  // Finishing the list says so once. A device that was already set up when the
  // app opened has nothing to announce.
  bool _finishedNow = false;

  @override
  void initState() {
    super.initState();
    _refresh();
    _timer = Timer.periodic(const Duration(seconds: 1), (_) => _refresh());
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  Future<void> _refresh() async {
    if (!isAndroid) return;
    final SetupStatus status;
    try {
      final map =
          await platformFFI.invokeMethod(AndroidChannel.kGetSetupStatus);
      if (map is! Map) return;
      status = SetupStatus.fromMap(map);
    } catch (err) {
      debugPrint('DeviceSetupCard: could not read the setup status: $err');
      return;
    }
    if (!mounted || status == _status) return;
    setState(() {
      if (_status != null && !_status!.complete && status.complete) {
        _finishedNow = true;
      }
      _status = status;
    });
    DeviceSetupCard.pending.value = !status.complete;
  }

  void _open(String step) =>
      platformFFI.invokeMethod(AndroidChannel.kOpenSetupStep, step);

  @override
  Widget build(BuildContext context) {
    final status = _status;
    if (status == null || (status.complete && !_finishedNow)) {
      return const SizedBox.shrink();
    }
    return PaddingCard(
      title: 'Set up this device',
      titleIcon: const Icon(Icons.checklist_outlined),
      child: SetupList(status: status, onOpen: _open),
    );
  }
}

/// The list itself, apart from where its status comes from.
class SetupList extends StatelessWidget {
  final SetupStatus status;
  final void Function(String step) onOpen;
  const SetupList({Key? key, required this.status, required this.onOpen})
      : super(key: key);

  @override
  Widget build(BuildContext context) {
    // Only the next one gets the button, so there is always one thing to do.
    final next = setupSteps
        .where((step) => status.granted[step.id] != true)
        .map((step) => step.id)
        .firstOrNull;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(next == null
            ? 'Everything is allowed. There is nothing else to do here.'
            : 'Allow these once so your support technician can help you '
                'without you having to do anything.'),
        const SizedBox(height: 8),
        for (final step in setupSteps) _row(context, step, step.id == next),
      ],
    );
  }

  Widget _row(BuildContext context, SetupStep step, bool isNext) {
    final theme = Theme.of(context);
    final done = status.granted[step.id] == true;
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 6),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Icon(done ? Icons.check_circle : Icons.radio_button_unchecked,
              color: done ? Colors.green : theme.disabledColor,
              semanticLabel: done ? 'Done' : 'Not done'),
          const SizedBox(width: 12),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(step.title,
                    style: const TextStyle(fontWeight: FontWeight.w600)),
                if (!done) Text(step.why, style: theme.textTheme.bodySmall),
                if (isNext) ..._action(step),
              ],
            ),
          ),
        ],
      ),
    );
  }

  List<Widget> _action(SetupStep step) {
    Widget button(String label, String target) => Padding(
          padding: const EdgeInsets.only(top: 6),
          child: ElevatedButton(
              onPressed: () => onOpen(target), child: Text(label)),
        );
    if (step.id != 'accessibility') return [button('Allow', step.id)];
    return [
      Padding(
        padding: const EdgeInsets.only(top: 6),
        child: Text('In the list that opens, find "${status.serviceName}" '
            '(on some devices under "Installed apps") and switch it on.'),
      ),
      button('Open accessibility settings', step.id),
      if (status.restricted) ...[
        const Padding(
          padding: EdgeInsets.only(top: 10),
          child: Text('If Android says the setting is restricted, open the app '
              'info page, tap the three dots at the top, choose "Allow '
              'restricted settings", then try again.'),
        ),
        button('Open app info', 'app_info'),
      ],
    ];
  }
}
