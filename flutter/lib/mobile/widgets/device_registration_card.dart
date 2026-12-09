import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:url_launcher/url_launcher.dart';

import '../../models/platform_model.dart';
import '../pages/server_page.dart' show PaddingCard;

// OpenDeskViewer: registration by link.
//
// A device installed from the generic APK has no enrollment token, so the
// service asks the platform for a claim and stores a short code and a link in
// these options (src/hbbs_http/sync.rs). This card shows them while the device
// is waiting to be approved and disappears once it is: the service clears the
// options the moment the approval comes back.
//
// The link is not opened automatically. The person holding the device is often
// the customer, and the page behind it is an administrator's sign-in; the code
// is what they read out to a technician, who approves it from their own
// browser. The button is there for the technician who is holding the device.
const _kClaimCodeOption = 'odv-claim-code';
const _kClaimUrlOption = 'odv-claim-url';

class DeviceRegistrationCard extends StatefulWidget {
  const DeviceRegistrationCard({Key? key}) : super(key: key);

  @override
  State<DeviceRegistrationCard> createState() => _DeviceRegistrationCardState();
}

class _DeviceRegistrationCardState extends State<DeviceRegistrationCard> {
  Timer? _timer;
  String _code = '';
  String _url = '';

  @override
  void initState() {
    super.initState();
    _refresh();
    _timer = Timer.periodic(const Duration(seconds: 2), (_) => _refresh());
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  Future<void> _refresh() async {
    final code = (await bind.mainGetOption(key: _kClaimCodeOption)).trim();
    final url = (await bind.mainGetOption(key: _kClaimUrlOption)).trim();
    if (!mounted || (code == _code && url == _url)) return;
    setState(() {
      _code = code;
      _url = url;
    });
  }

  @override
  Widget build(BuildContext context) {
    if (_code.isEmpty) return const SizedBox.shrink();
    final theme = Theme.of(context);
    return PaddingCard(
      title: 'Register this device',
      titleIcon: const Icon(Icons.how_to_reg_outlined),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Text(
              'Give this code to your support technician. They approve it from '
              'the portal, and the device finishes setting itself up.'),
          const SizedBox(height: 12),
          Center(
            child: SelectableText(
              _code,
              style: theme.textTheme.headlineMedium?.copyWith(
                fontFamily: 'monospace',
                fontWeight: FontWeight.bold,
                letterSpacing: 4,
              ),
            ),
          ),
          const SizedBox(height: 4),
          Center(
            child: Text('The code changes every ten minutes until it is used.',
                style: theme.textTheme.bodySmall),
          ),
          if (_url.isNotEmpty) ...[
            const SizedBox(height: 12),
            Row(
              children: [
                Expanded(
                  child: ElevatedButton.icon(
                    icon: const Icon(Icons.open_in_browser),
                    label: const Text('Open registration page'),
                    onPressed: () => launchUrl(Uri.parse(_url),
                        mode: LaunchMode.externalApplication),
                  ),
                ),
                const SizedBox(width: 8),
                IconButton(
                  tooltip: 'Copy link',
                  icon: const Icon(Icons.copy),
                  onPressed: () =>
                      Clipboard.setData(ClipboardData(text: _url)),
                ),
              ],
            ),
          ],
        ],
      ),
    );
  }
}
