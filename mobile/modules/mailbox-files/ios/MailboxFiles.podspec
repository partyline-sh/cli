Pod::Spec.new do |s|
  s.name = 'MailboxFiles'
  s.version = '1.0.0'
  s.summary = 'Private mailbox file permissions'
  s.description = s.summary
  s.license = { :type => 'MIT' }
  s.author = 'Partyline'
  s.homepage = 'https://partyline.sh'
  s.platforms = { :ios => '16.0' }
  s.source = { :git => '' }
  s.static_framework = true
  s.dependency 'ExpoModulesCore'
  s.source_files = '**/*.{h,m,mm,swift}'
end
