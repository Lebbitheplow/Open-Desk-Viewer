import 'package:flutter/material.dart';
import 'package:flutter_hbb/mobile/widgets/device_setup_card.dart';
import 'package:flutter_test/flutter_test.dart';

Map<String, Object> report(
        {bool notifications = true,
        bool battery = true,
        bool overlay = true,
        bool accessibility = true,
        bool restricted = false}) =>
    {
      'notifications': notifications,
      'battery': battery,
      'overlay': overlay,
      'accessibility': accessibility,
      'restricted': restricted,
      'service_name': 'OpenDeskViewer Input',
    };

void main() {
  Future<List<String>> pump(
      WidgetTester tester, Map<String, Object> map) async {
    final opened = <String>[];
    await tester.pumpWidget(MaterialApp(
        home: Scaffold(
            body: SingleChildScrollView(
                child: SetupList(
                    status: SetupStatus.fromMap(map), onOpen: opened.add)))));
    return opened;
  }

  testWidgets('offers one button, for the first thing missing', (tester) async {
    final opened =
        await pump(tester, report(battery: false, accessibility: false));
    expect(find.byIcon(Icons.check_circle), findsNWidgets(2));
    expect(find.byType(ElevatedButton), findsOneWidget);
    await tester.tap(find.text('Allow'));
    expect(opened, ['battery']);
  });

  testWidgets('names the switch to look for', (tester) async {
    final opened = await pump(tester, report(accessibility: false));
    expect(find.textContaining('OpenDeskViewer Input'), findsOneWidget);
    expect(find.text('Open app info'), findsNothing);
    await tester.tap(find.text('Open accessibility settings'));
    expect(opened, ['accessibility']);
  });

  testWidgets('explains a restricted setting only where there is one',
      (tester) async {
    final opened =
        await pump(tester, report(accessibility: false, restricted: true));
    await tester.tap(find.text('Open app info'));
    expect(opened, ['app_info']);
  });

  testWidgets('says so when everything is allowed', (tester) async {
    await pump(tester, report());
    expect(find.textContaining('Everything is allowed'), findsOneWidget);
    expect(find.byType(ElevatedButton), findsNothing);
  });

  test('a grant the device did not report counts as missing', () {
    expect(SetupStatus.fromMap({}).complete, isFalse);
    expect(SetupStatus.fromMap(report()).complete, isTrue);
  });
}
