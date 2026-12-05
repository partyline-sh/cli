/* global __dirname */
const { withEntitlementsPlist, withInfoPlist, withDangerousMod, withXcodeProject } = require('expo/config-plugins');
const fs = require('node:fs');
const path = require('node:path');
const plist = require('@expo/plist').default;
const name = 'PartylineNotify';
const bundleIdentifier = 'sh.partyline.mobile.notify';
const appGroup = 'group.sh.partyline.mobile.mailbox';
const keychainGroup = '$(AppIdentifierPrefix)sh.partyline.mobile.mailbox';
const entitlements = { 'com.apple.security.application-groups': [appGroup], 'keychain-access-groups': [keychainGroup] };
const info = {
  CFBundleIdentifier: '$(PRODUCT_BUNDLE_IDENTIFIER)', CFBundleExecutable: '$(EXECUTABLE_NAME)',
  CFBundleName: '$(PRODUCT_NAME)', CFBundlePackageType: 'XPC!', CFBundleShortVersionString: '$(MARKETING_VERSION)',
  CFBundleVersion: '$(CURRENT_PROJECT_VERSION)', MailboxKeychainGroup: keychainGroup,
  NSExtension: { NSExtensionPointIdentifier: 'com.apple.usernotifications.service',
    NSExtensionPrincipalClass: '$(PRODUCT_MODULE_NAME).NotificationService' },
};
function writeFiles(root) {
  const directory = path.join(root, name);
  fs.mkdirSync(directory, { recursive: true });
  for (const file of ['NotificationService.swift', 'MailboxBatch.swift']) {
    fs.copyFileSync(path.join(__dirname, 'notify', file), path.join(directory, file));
  }
  fs.copyFileSync(path.join(__dirname, '../modules/mailbox-files/ios/SharedMailbox.swift'), path.join(directory, 'SharedMailbox.swift'));
  fs.writeFileSync(path.join(directory, 'Info.plist'), plist.build(info));
  fs.writeFileSync(path.join(directory, `${name}.entitlements`), plist.build(entitlements));
}
function configureProject(project, config) {
  const existing = Object.entries(project.pbxNativeTargetSection()).find(([, t]) => t.name?.replaceAll('"', '') === name);
  const host = project.getFirstTarget();
  const hostList = project.pbxXCConfigurationList()[host.firstTarget.buildConfigurationList];
  const hostSettings = project.pbxXCBuildConfigurationSection()[hostList.buildConfigurations[0].value].buildSettings;
  // xcode.addTargetDependency silently skips projects without these sections (fresh Expo templates).
  project.hash.project.objects.PBXTargetDependency ??= {};
  project.hash.project.objects.PBXContainerItemProxy ??= {};
  const target = existing ? { uuid: existing[0], pbxNativeTarget: existing[1] } : project.addTarget(name, 'app_extension', name, bundleIdentifier);
  if (!existing) {
    const group = project.addPbxGroup([], name, name);
    project.addToPbxGroup(group.uuid, project.getFirstProject().firstProject.mainGroup);
    project.addBuildPhase([], 'PBXSourcesBuildPhase', 'Sources', target.uuid);
    project.addBuildPhase([], 'PBXFrameworksBuildPhase', 'Frameworks', target.uuid);
    for (const file of ['NotificationService.swift', 'SharedMailbox.swift', 'MailboxBatch.swift']) {
      project.addSourceFile(file, { target: target.uuid }, group.uuid);
    }
  }
  const list = project.pbxXCConfigurationList()[target.pbxNativeTarget.buildConfigurationList];
  for (const { value } of list.buildConfigurations) {
    Object.assign(project.pbxXCBuildConfigurationSection()[value].buildSettings, {
      INFOPLIST_FILE: `${name}/Info.plist`, CODE_SIGN_ENTITLEMENTS: `${name}/${name}.entitlements`,
      SWIFT_VERSION: '5.0', APPLICATION_EXTENSION_API_ONLY: 'YES', TARGETED_DEVICE_FAMILY: '"1,2"',
      IPHONEOS_DEPLOYMENT_TARGET: hostSettings.IPHONEOS_DEPLOYMENT_TARGET || '16.0',
      CURRENT_PROJECT_VERSION: config.ios?.buildNumber || '1', MARKETING_VERSION: config.version || '1.0',
      ...(hostSettings.DEVELOPMENT_TEAM ? { DEVELOPMENT_TEAM: hostSettings.DEVELOPMENT_TEAM } : {}),
    });
  }
  return project;
}
module.exports = function withNotifyExtension(config) {
  config.extra ??= {}; config.extra.eas ??= {}; config.extra.eas.build ??= {};
  config.extra.eas.build.experimental ??= {};
  const experimental = config.extra.eas.build.experimental;
  experimental.ios ??= {};
  const extensions = experimental.ios.appExtensions ??= [];
  if (!extensions.some(e => e.targetName === name)) extensions.push({ targetName: name, bundleIdentifier, entitlements });
  config = withEntitlementsPlist(config, c => {
    // Keep the host's default keychain private: SecureStore pairing and decryption keys use it.
    const privateGroup = `$(AppIdentifierPrefix)${c.ios.bundleIdentifier}`;
    c.modResults['keychain-access-groups'] = [privateGroup, ...(c.modResults['keychain-access-groups'] || []).filter(g => g !== privateGroup)];
    for (const [key, values] of Object.entries(entitlements)) c.modResults[key] = [...new Set([...(c.modResults[key] || []), ...values])];
    return c;
  });
  config = withInfoPlist(config, c => { c.modResults.MailboxKeychainGroup = keychainGroup; return c; });
  config = withDangerousMod(config, ['ios', c => { writeFiles(c.modRequest.platformProjectRoot); return c; }]);
  return withXcodeProject(config, c => { configureProject(c.modResults, c); return c; });
};
module.exports.writeFiles = writeFiles;
module.exports.configureProject = configureProject;
