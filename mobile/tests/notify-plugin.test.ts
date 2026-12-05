import { createRequire } from 'node:module';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { expect, it } from 'vitest';
const require = createRequire(import.meta.url);
const plugin = require('../plugins/with-notify-extension');
const xcode = require('xcode');
const plist = require('@expo/plist').default;
it('generates and re-applies a complete embedded extension on a hermetic fixture', async () => {
  const root = mkdtempSync(join(tmpdir(), 'partyline-notify-'));
  try {
    const project = xcode.project(join(import.meta.dirname, 'fixtures/notify.pbxproj')); project.parseSync();
    const config = { name: 'Partyline', slug: 'partyline', version: '0.1.5', ios: { bundleIdentifier: 'sh.partyline.mobile', buildNumber: '30' } };
    const applied = plugin(structuredClone(config));
    const request = { platformProjectRoot: root };
    await applied.mods.ios.dangerous({ ...applied, modRequest: request });
    await applied.mods.ios.xcodeproj({ ...applied, modRequest: request, modResults: project });
    const first = project.writeSync();
    plugin.configureProject(project, config); plugin.writeFiles(root);
    expect(project.writeSync()).toBe(first);
    plugin.configureProject(project, { ...config, ios: { ...config.ios, buildNumber: '31' } });
    const updated = Object.values(project.pbxXCBuildConfigurationSection()).filter((c: any) => c.buildSettings?.PRODUCT_BUNDLE_IDENTIFIER === '"sh.partyline.mobile.notify"') as any[];
    expect(updated).toHaveLength(2);
    expect(updated.every(c => c.buildSettings.CURRENT_PROJECT_VERSION === '31')).toBe(true);
    plugin.configureProject(project, config);
    const targets = Object.values(project.pbxNativeTargetSection()).filter((t: any) => t.isa === 'PBXNativeTarget') as any[];
    expect(targets).toHaveLength(2);
    const target = targets.find(t => t.name === '"PartylineNotify"');
    expect(target.productType).toBe('"com.apple.product-type.app-extension"');
    const settings = Object.values(project.pbxXCBuildConfigurationSection()).filter((c: any) => c.isa === 'XCBuildConfiguration') as any[];
    expect(settings.filter(c => c.buildSettings.PRODUCT_BUNDLE_IDENTIFIER === 'sh.partyline.mobile')).toHaveLength(2);
    for (const c of settings.filter(c => c.buildSettings.PRODUCT_BUNDLE_IDENTIFIER === '"sh.partyline.mobile.notify"')) {
      expect(c.buildSettings).toMatchObject({ CODE_SIGN_ENTITLEMENTS: 'PartylineNotify/PartylineNotify.entitlements',
        APPLICATION_EXTENSION_API_ONLY: 'YES', DEVELOPMENT_TEAM: 'TESTTEAM', CURRENT_PROJECT_VERSION: '30' });
    }
    expect(first).toContain('NotificationService.swift in Sources');
    expect(first).toContain('SharedMailbox.swift in Sources');
    expect(first).toContain('MailboxBatch.swift in Sources');
    expect(first).toContain('dstSubfolderSpec = 13');
    expect(first).toContain('PartylineNotify.appex');
    expect(Object.values(project.hash.project.objects.PBXTargetDependency).filter((d: any) => d.isa === 'PBXTargetDependency')).toHaveLength(1);
    const info = plist.parse(readFileSync(join(root, 'PartylineNotify/Info.plist'), 'utf8'));
    expect(info.NSExtension).toEqual({ NSExtensionPointIdentifier: 'com.apple.usernotifications.service', NSExtensionPrincipalClass: '$(PRODUCT_MODULE_NAME).NotificationService' });
    const extension = plist.parse(readFileSync(join(root, 'PartylineNotify/PartylineNotify.entitlements'), 'utf8'));
    const app = await applied.mods.ios.entitlements({ ...applied, modResults: { 'keychain-access-groups': ['private-existing'] } });
    expect(app.modResults['com.apple.security.application-groups']).toEqual(extension['com.apple.security.application-groups']);
    expect(extension['keychain-access-groups']).toEqual(['$(AppIdentifierPrefix)sh.partyline.mobile.mailbox']);
    const hostInfo = await applied.mods.ios.infoPlist({ ...applied, modResults: {} });
    expect(hostInfo.modResults.MailboxKeychainGroup).toBe(info.MailboxKeychainGroup);
    expect(app.modResults['keychain-access-groups'][0]).toBe('$(AppIdentifierPrefix)sh.partyline.mobile');
    expect(app.modResults['keychain-access-groups']).toContain('private-existing');
    expect(extension['keychain-access-groups']).not.toContain('private-existing');
    expect(applied.extra.eas.build.experimental.ios.appExtensions).toHaveLength(1);
    for (const file of ['NotificationService.swift', 'MailboxBatch.swift']) expect(readFileSync(join(root, 'PartylineNotify', file), 'utf8')).toBe(readFileSync(join(import.meta.dirname, '../plugins/notify', file), 'utf8'));
    // Parse the serialized PBX again: malformed object references must not hide behind an in-memory fixture.
    const parser = require('xcode/lib/parser/pbxproj'); expect(parser.parse(first).project.rootObject).toBeTruthy();
  } finally { rmSync(root, { recursive: true, force: true }); }
});
it('keeps Swift authority and persistence limited to the mailbox and encrypted inbox', () => {
  const swift = readFileSync(join(import.meta.dirname, '../plugins/notify/NotificationService.swift'), 'utf8');
  const shared = readFileSync(join(import.meta.dirname, '../modules/mailbox-files/ios/SharedMailbox.swift'), 'utf8');
  expect(swift).toContain('SharedMailbox.write(try JSONEncoder().encode(batch), file)');
  expect(swift.indexOf('SharedMailbox.write(try JSONEncoder().encode(batch), file)')).toBeLessThan(swift.indexOf('post(relay + "/mailbox/ack"'));
  expect(swift).toContain('addingTimeInterval(20)'); expect(swift).toContain('pending?.invalidateAndCancel()');
  expect(swift).toContain('completionHandler(nil)'); expect(swift).toContain('body.count + data.count <= 524288');
  expect(swift).not.toMatch(/print\(|NSLog|privateKey|decrypt|request.content.userInfo/);
  expect(shared).toContain('0o600'); expect(shared).toContain('0o700'); expect(shared).toContain('fsync(fd)');
  expect(shared).toContain('kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly');
  expect(shared).toContain('completeUntilFirstUserAuthentication');
});

it('states bounded contiguous validation in a pure Swift batch function', () => {
  const batch = readFileSync(join(import.meta.dirname, '../plugins/notify/MailboxBatch.swift'), 'utf8');
  expect(batch).toContain('func position(after: Int64) throws -> Int64');
  expect(batch).toContain('ack <= after'); expect(batch).toContain('high <= limit');
  expect(batch).toContain('envelopes.count <= 10'); expect(batch).toContain('(48...32768).contains(bytes.count)');
  expect(batch).toContain('bytes.base64EncodedString() == e.data'); expect(batch).toContain('from == position + 1');
  expect(batch).not.toMatch(/URLSession|FileManager|SecItem|print\(/);
});
