import { createContext, useContext, useState, type ReactNode } from 'react'
import { setApiLang } from './api'

// The pages' text in English and Chinese. The API answers errors as keys (err_*), translated here too.
const en = {
  // common
  regions: 'Regions', regions_p: 'The regions relay servers are in. A region typed for a server that is not here is added by itself; name it in both languages here.', add_region: 'Add a region', edit_region: 'Edit the region', region_drawer_p: 'Its code stays; its names show in the console and to users in their language.', region_code_p: 'Lower case letters, digits and dashes (made from what is typed).', order: 'Order', order_p: 'Smaller first.', no_regions: 'No regions yet', no_regions_p: 'Add one here, or type one when adding a relay server.', delete_region_t: 'Delete the region?', delete_region_p: 'It goes from the library.', delete_region_used: 'Servers are in it ({nodes}): move them first.', region_ph: 'tokyo, ap-northeast…', region_p: 'Pick one, or type a new one: it is added to the regions.', node_plans: 'Plans', node_plans_p: 'The plans whose sessions may use this server. None ticked: every plan.', all_plans: 'Every plan', nodes_search: 'Name, id, region or address', actions: 'Actions', err_region_used: 'Relay servers are in that region.', 
  subs_search: 'Account, note or source', revoke_invite_t: 'Revoke the invite?', revoke_invite_p: 'Its link stops working; accounts made with it stay.', signup_default: 'Sign-up default', err_plan_default: 'New accounts get this plan: set another default first (Registration).',
  groups: 'User groups', groups_p: 'Accounts gathered to be offered custom plans together.', add_group: 'Add a group', edit_group: 'Edit the group', group_drawer_p: 'Its members by login or e-mail, one a line.', members: 'Members', members_p: 'One login or e-mail a line (or commas). Ones not found are said after saving.', members_n: '{n} members', custom_plans: 'Custom plans', no_groups: 'No groups yet', no_groups_p: 'A group lets a custom plan be offered to many accounts.', no_groups_yet: 'No groups yet (User groups).', delete_group_t: 'Delete the group?', delete_group_p: 'The plans naming it stop offering themselves to its members; what they have now stays.', account_groups_p: 'The custom plans for these groups are offered to this account.', plan_scope: 'Who sees it', scope_public: 'Public', scope_custom: 'Custom', scope_internal: 'Internal', scope_public_p: 'On the pricing page and every account\'s plan page.', scope_custom_p: 'Offered only to the groups and accounts named below, on their plan page; nowhere else.', scope_internal_p: 'Only here, in the console.', for_groups: 'For these groups', for_accounts: 'And these accounts', for_accounts_p: 'One login or e-mail a line.', not_found_logins: 'Not found: {logins}', custom_for_them: 'custom, for them', custom_not_for: 'custom, not for them', not_for_t: 'This custom plan is not for this account', not_for_p: 'It names other accounts and groups.', assign_anyway: 'Assign it to this account anyway', err_plan_not_for: 'That custom plan is not for this account.', offered_to_you: 'Offered to you', 
  audit_search: 'Who, what, target or address', pages: 'Pages', total_rows: '{n} in all', page_no: 'Page', jump_to: 'Go', page_size: 'Rows a page', per_page: '{n} a page', retry: 'Retry', 
  copy: 'Copy', copied: 'Copied', save: 'Save', cancel: 'Cancel', confirm: 'Confirm', create: 'Create', edit: 'Edit', delete: 'Delete',
  more: 'More', prev: 'Previous', next: 'Next', yes: 'Yes', no: 'No', none: 'None', all: 'All', now: 'now', of: 'of', unlimited: 'Unlimited',
  loading_failed: 'This could not be loaded', nothing_found: 'Nothing found', view_all: 'View all', back_home: 'Back home', back_login: 'Back to log in',
  ok_done: 'Done', ok_saved: 'Saved', ok_created: 'Created', ago_now: 'just now', ago_min: '{n} min ago', ago_hour: '{n} h ago', ago_day: '{n} d ago',
  online: 'Online', offline: 'Offline', status: 'Status', state: 'State', name: 'Name', description: 'Description', note: 'Note', when: 'When', time: 'Time',
  ip: 'IP', key: 'Key', code: 'Code', host: 'Host', region: 'Region', period: 'Period', source: 'Source', by: 'By', who: 'Who', what: 'What', target: 'Target',
  level: 'Level', plan: 'Plan', month: 'month', months: 'Months', months_short: 'mo', free: 'Free', speed: 'Speed', usage: 'Usage', relayed: 'Relayed',
  language: 'Language', footer_what: 'signaling and relays for YCode remote', notfound_t: 'Nothing here', computer: 'Computer', computers: 'Computers',
  unnamed: 'Unnamed computer', last_seen: 'Last seen', expires: 'Expires', uses_left: 'Uses left', share_codes: 'Share codes', added: 'Added',
  sessions: 'Sessions', created: 'Created', enrolled: 'Enrolled', owner: 'Owner', number: 'Number', disabled: 'Disabled', frozen: 'Frozen',
  // nav
  nav_overview: 'Overview', nav_computers: 'Computers', nav_add: 'Add a computer', nav_shares: 'Share codes', nav_plan: 'Plan & usage', nav_nodes: 'Relay nodes', pref_use: 'Use', pref_chosen: 'In use', pref_choose: 'Use', pref_auto: 'Automatic', pref_auto_p: 'The nearest by what the called computer measured, else the one with the most room.', pref_by_web: 'the web page', pref_by_computer: 'computer', pref_changed: 'Changed to {name} by {who}, {when}', pref_changed_p: 'Every computer of the account follows it from its next connection. It is changed only on a computer of yours: in YCode, Settings › Devices & remote › Relay node in use, or ycode remote relay. Not you? Change it back there.', pref_undo: 'Back to {name}', pref_fallback_t: '{name} cannot take sessions now', pref_fallback_p: 'It is offline, full, or no longer in your plan: sessions use the automatic choice meanwhile. Your choice is kept.', err_not_in_plan: 'That relay node is not in your plan.',
  nodes_p: 'The relay servers sessions can go through when a direct connection is not possible. Your plan says which; your computers measure how far each is.', in_plan: 'In your plan', not_in_plan: 'Not in your plan', load: 'Load', measured_by: 'Measured from {name}', no_measure: 'No computer has measured yet: YCode on a computer with remote on does it every few minutes.', no_answer: 'no answer', loss: 'loss', no_nodes_user: 'No relay servers yet', tier: 'Tier', tier_p: 'Plans name the tiers they include (empty: standard).', tiers: 'Relay node tiers', tiers_p: 'Comma-separated; empty: every tier.', all_tiers: 'All tiers', edit_node: 'Edit the relay server', edit_node_p: 'Its tier decides which plans use it; calls already running stay.',
  nav_security: 'Security', nav_settings: 'Settings', nav_console: 'Console', nav_g_computers: 'Computers', nav_g_account: 'Account',
  nav_g_manage: 'Manage', nav_g_business: 'Business', nav_g_infra: 'Infrastructure', nav_g_settings: 'Settings', to_app: 'My account', logout: 'Log out',
  open_app: 'Open my account', login: 'Log in', signup: 'Sign up', get_started: 'Get started',
  // landing
  land_cap: 'YCode remote', land_title: 'Your computers, from anywhere.',
  land_lead: 'This platform finds your machines and relays end-to-end encrypted sessions between your devices and them. It never sees what you do there.',
  land_t1: 'platform imported', land_t2: 'this computer is yours',
  land_f1_t: 'One account, all your machines', land_f1_p: 'Add a computer with a code, see which are online, take one out when it is gone.',
  land_f2_t: 'End to end', land_f2_p: 'Sessions are encrypted between the two YCodes. The relay passes ciphertext only and can let no one in.',
  land_f3_t: 'Self-hostable', land_f3_p: 'The same platform runs anywhere: one binary, one command. Point YCode at your own.',
  land_use_cap: 'Use it', land_use_t: 'This platform in YCode', land_use_p: 'Import this link once on each computer and device (Settings › Devices & remote).',
  pricing_cap: 'Pricing', pricing_t: 'Plans', pricing_p: 'Relayed traffic counts on the account that owns the computer. Direct connections are free.',
  feat_bytes: '{n} relayed a month', feat_bytes_unlimited: 'Unlimited relayed traffic', feat_kbps: 'Relay up to {n}', feat_kbps_unlimited: 'Full-speed relay',
  feat_hosts: 'Up to {n} computers', feat_hosts_unlimited: 'Unlimited computers', feat_e2e: 'End-to-end encrypted sessions', current_plan: 'Current plan',
  // auth
  login_t: 'Welcome back', login_p: 'Log in to your account', reauth_t: 'Log in again', reauth_p: 'The console wants a login from the last 12 hours.',
  f_login: 'Login name', f_login_or_email: 'Login name or e-mail', f_password: 'Password', f_password2: 'Password again', f_name: 'Name',
  f_email: 'E-mail', f_email_opt: 'E-mail (optional)', f_old_password: 'Current password', f_new_password: 'New password',
  forgot: 'Forgot it?', no_account: 'No account yet?', have_account: 'Already have an account?', captcha_note: 'A quick check runs in your browser first.',
  checking: 'Checking…', unverified_t: 'Confirm your e-mail first', unverified_p: 'We sent you a link when you signed up.', resend: 'Send it again', resent: 'Sent. Check your inbox.',
  signup_t: 'Create an account', signup_closed: 'Sign-up is closed on this platform. Ask its operator for an account.',
  signup_need_invite: 'This platform signs up by invitation: open the invite link you were given.', signup_invited: 'You were invited. Choose a login name and a password.',
  signup_open_desc: 'Choose a login name and a password.', domains_only: 'Only addresses at {d}.', email_verify_note: 'We will send a link to confirm it.',
  pw_hint: '8 characters at least.', check_mail_t: 'Check your inbox', check_mail_p: 'We sent a link to {email}. Open it to confirm your account.',
  pending_t: 'Waiting for approval', pending_p: 'Your account was created. The operator approves new accounts; you can log in once they do.',
  forgot_t: 'Reset your password', forgot_p: 'We will e-mail you a link to choose a new one.', forgot_sent: 'If there is such an account with an e-mail, a link is on its way.',
  send_link: 'Send the link', reset_t: 'Choose a new password', reset_p: 'Your other sessions will be signed out.', reset_go: 'Set the password',
  verifying: 'Confirming your e-mail…', verify_failed: 'This link does not work', verified_pending: 'Your e-mail is confirmed. The operator still has to approve your account.',
  // overview
  hello: 'Hello, {name}', overview_p: 'Your computers, your plan and what they used this period.', add_computer: 'Add a computer',
  online_of_total: 'online of all', this_period: 'This period', until: 'until {d}', no_expiry: 'no end date', free_level: 'the free level',
  logins: 'Logins', logins_hint: 'computers and devices logged in', your_computers: 'Your computers', your_computers_p: 'Hosts this account owns.',
  no_computers: 'No computers yet', no_computers_p: 'Add one with a code: it takes a minute.', usage_history: 'Relayed traffic', usage_history_p: 'Per billing period',
  // computers
  computers_p: 'Hosts this account owns: logged in or added with a code in YCode.', rename: 'Rename', rename_t: 'Rename this computer',
  rename_p: 'The name shown here and in YCode. Empty: its host name.', remove: 'Remove', remove_t: 'Take this computer out of your account?',
  confirm_remove: 'Its share codes stop working and it is signed out. Add it again with a new code.',
  // add
  add_p: 'Make a code here and type it in YCode on the computer: no password needed there.', by_code: 'With a code', by_login: 'With your password',
  claim_t: 'A one-time code', claim_p: 'Valid for 15 minutes, once. The computer joins your account when it uses it.', make_code: 'Make a code', new_code: 'Make a new code',
  expires_in: 'Expires in', waiting_host: 'Waiting for the computer…', joined_t: 'The computer joined your account', joined_p: 'It is listed under Computers.',
  on_host: 'On the computer', on_host_p: 'In YCode, as below.', claim_step1: 'Import this platform (Settings › Devices & remote › Platform, or the command line):',
  claim_step2: 'Turn remote on and enter the code there, or run:', claim_step3: 'The computer appears here within seconds.',
  login_way_t: 'Log in on the computer', login_way_p: 'Or log in with your account in YCode on the computer itself:',
  browser_way: 'Easiest: in YCode on the computer, Settings › Devices & remote › "Log in with the browser" (or ycode remote link) opens this site; allow it here.',
  link_t: 'Add this computer to your account?', link_p: 'YCode on a computer asked to join your account. Allow it only if you started this yourself.',
  link_code: 'Check that YCode shows the same code', link_name: 'Computer', link_from: 'From', link_asked: 'Asked',
  link_allow: 'Allow', link_deny: 'Deny', link_done_t: 'Allowed', link_done_p: 'The computer joins your account within seconds; it will be listed under Computers.',
  link_denied_t: 'Denied', link_denied_p: 'The computer was told no. You can close this page.', link_none: 'No link to answer here: open the page YCode opened.',
  // shares
  shares_p: 'Codes your computers made to let a device pair. Only the first part is shown: the rest never reaches the platform.',
  no_shares: 'No live share codes', no_shares_p: 'Make one on a computer in YCode (Settings › Devices & remote).', void: 'Void',
  void_t: 'Void this share code?', void_p: 'Devices can no longer pair with it.',
  // plan
  plan_usage: 'Plan & usage', plan_usage_p: 'Your plan, this period and the plans available.', quota_out_t: "This period's traffic is used up",
  quota_out_p: 'Relayed sessions run slowly and new ones are refused until the next period or an upgrade.', plans_available: 'Plans',
  contact_to_buy: 'To change your plan, contact the operator.', upgrade: 'Upgrade', switch: 'Switch', get_plan: 'Get {name}',
  contact_p: 'Plans are set up by the operator. Contact them:', no_contact: 'The operator has not given contact details yet.', sub_history: 'Subscription history',
  until_col: 'Until', src_manual: 'Operator', src_signup: 'Sign-up', src_expired: 'Expired', src_payment: 'Payment',
  // security
  security_t: 'Security', security_p: 'Where you are logged in, your browsers and your password.', logins_t: 'Logged in computers and devices',
  logins_p: 'Signing one out ends its session there.', no_logins: 'Not logged in anywhere', a_device: 'A device', sign_out: 'Sign out',
  signout_t: 'Sign this login out?', confirm_signout: 'Its session ends now; it has to log in again.', sessions_t: 'Web sessions', sessions_p: 'Browsers logged in to this site.',
  sign_out_others: 'Sign out the others', browser: 'Browser', last_used: 'Last used', this_one: 'This one', password: 'Password',
  password_p: 'Changing it signs out your other browsers. YCode stays logged in.', pw_change_hint: '8 characters at least.', change_password: 'Change password',
  // settings
  settings_t: 'Settings', settings_p: 'Your profile and language.', profile: 'Profile', language_p: 'The language of these pages.',
  // console: dashboard
  dashboard: 'Dashboard', dashboard_p: 'The platform now. Refreshed every 10 seconds.', pending_n: '{n} accounts wait for approval', review: 'Review',
  s_hosts: 'Hosts online', s_hosts_p: '{n} enrolled', s_devices: 'Devices online', s_devices_p: 'clients logged in', s_sessions: 'Sessions', s_sessions_p: '{n} relay allocations',
  s_relayed: 'Relayed today', s_relayed_p: 'by sessions that ended (UTC)', s_accounts: 'Accounts', s_accounts_p: '{n} pending', s_paid: 'Paying', s_paid_p: 'on a plan above free',
  s_exhausted: 'Over quota', s_exhausted_p: 'accounts throttled now', s_nodes: 'Relay nodes', s_nodes_p: 'online', recent_calls: 'Recent calls', no_calls: 'No calls',
  caller: 'Caller', callee: 'Callee', result: 'Result', relay: 'Relay', duration: 'Duration',
  // devices
  devices: 'Devices', devices_p: 'Every host enrolled on this platform.', devices_search: 'Number, name, host or owner', disable: 'Disable', enable: 'Enable',
  disable_dev_t: 'Disable this host?', disable_dev_p: 'It is refused at login and its connection ends now.', reason: 'Reason', unfreeze: 'Unfreeze',
  clear_owner: 'Clear the owner', clear_owner_t: 'Clear its owner?', clear_owner_p: 'Its share codes stop working and it is signed out of that account.',
  record: 'Record', model: 'Model', serial: 'Serial', key_gen: 'Key generation', cert_until: 'Certificate until', frozen_until: 'Frozen until',
  connection: 'Connection', since: 'Since', program: 'Program', its_calls: 'Its calls',
  // accounts
  accounts: 'Accounts', accounts_p: 'Who can log in, own hosts and use the console.', accounts_search: 'Login, name, e-mail or id', new_account: 'New account',
  new_account_p: 'An account the operator makes: no invite, approval or e-mail check.', can_console: 'May use the console', account: 'Account',
  admin: 'Admin', admins: 'Admins', pending: 'Pending', unverified: 'Unverified', approve: 'Approve', reject: 'Reject', reject_t: 'Reject this sign-up?',
  reject_p: 'The account is deleted.', set_plan: 'Set the plan', set_plan_p: 'The account moves to this plan now; a new billing period starts.',
  length: 'Length', until_hint: 'Empty: no end date.', note_ph: 'An order number, a reason…', reset_pw: 'Reset the password', reset_pw_t: "Reset this account's password?",
  reset_pw_p: 'A temporary password is made; its browsers are signed out.', mark_verified: 'Mark the e-mail confirmed', make_admin: 'Make admin', unadmin: 'Remove admin',
  disable_acc_t: 'Disable this account?', disable_acc_p: 'It is signed out everywhere and cannot log in.', delete_acc_t: 'Delete this account?',
  delete_acc_p: 'Its hosts lose their owner and their share codes stop working. This cannot be undone.', temp_pw: 'The temporary password, shown once',
  no_subs: 'No subscription changes', monthly: 'Monthly traffic',
  // plans
  plans: 'Plans', plans_p: 'Levels users subscribe to. Level 0 is the free one every account has.', new_plan: 'New plan', edit_plan: 'Edit plan',
  plan_dialog_p: "Traffic, speed and computers; prices are shown to users (payment comes later: the operator sets plans up).", monthly_gb: 'GB a month',
  speed_kbps: 'Relay kbps', max_hosts: 'Max computers', zero_unlimited: '0: unlimited', prices: 'Prices', prices_p: 'Months, currency, amount.',
  currency: 'Currency', amount: 'Amount', add_price: 'Add a price', public: 'Listed', public_p: 'Shown to users in the plans.', off: 'Withdrawn',
  off_p: 'No longer offered; accounts on it keep it until it ends.', hidden: 'Hidden', delete_plan_t: 'Delete this plan?', delete_plan_p: 'Only a plan no account is on can go.',
  subscriptions: 'Subscriptions', subscriptions_p: 'Every change of an account’s plan.',
  // invites
  invites: 'Invites', invites_p: 'Sign-up links, for sign-up by invitation.', invite_link: 'The invite link, shown once', new_invite: 'New invite',
  uses: 'Uses', valid_days: 'Days (0: never expires)', make_link: 'Make the link', no_invites: 'No invites', left: 'Left', expired: 'Expired', revoke: 'Revoke',
  // servers
  servers: 'Servers', servers_p: 'This server and the relay nodes that carry sessions for it.', add_node: 'Add a relay node',
  add_node_p: 'A machine that relays sessions: it joins with a token and takes calls the platform puts on it.', node_made: 'The relay node is made',
  node_made_p: 'Its join token is shown once. Run the command on that machine.', join_token: 'Join token', run_on_node: 'On the node',
  run_on_node_p: 'Put its public address in --public; --cert/--key for a real certificate.',
  regen_node: 'Install command again', regen_node_t: 'Make a new install command?', regen_node_p: 'A new join token: the old command stops working. Install the node with the new one.', regen_node_online_p: 'This node is online now: its connection ends and the old token stops working. Install it again with the new command (on that machine: the same line, it replaces the old service).', install_linux: 'Linux service', install_manual: 'By hand', install_linux_p: 'On that machine, as root: installs it as a systemd service from this platform and joins (its address found by itself). Open TCP 443 and UDP 3478 (on a public IP other than the platform\'s, UDP 3478 also answers the computers\' NAT probes).', install_docker_p: 'Put its public address in YCP_PUBLIC. The token goes in by the environment, not the command line it runs with.', this_server: 'This server', this_server_p: 'Relays sessions itself too.',
  udp_relay: 'UDP relay', ws_relay: 'WS relay', capacity: 'Capacity', nodes_only: 'nodes only', node_endpoint: 'Node endpoint', no_nodes: 'No relay nodes',
  no_nodes_p: 'Add one to carry sessions closer to users or to take load off this server.', delete_node_t: 'Delete this relay node?',
  delete_node_p: 'Its token stops working and its connection ends.',
  // calls, audit
  calls: 'Calls', calls_p: 'The last call records.', calls_search: 'A number', audit: 'Audit log', audit_p: "The console's changes.", no_audit: 'Nothing yet',
  // registration
  registration: 'Registration', registration_p: 'Who may sign up and how; the mail server.', signup_rules: 'Sign-up', signup_rules_p: 'How new accounts come.',
  signup_mode: 'Sign-up', signup_off: 'Closed', signup_invite: 'By invitation', signup_open: 'Open', email_verify: 'Confirm e-mail addresses',
  email_verify_p: 'New accounts confirm their e-mail by a link before they can log in.', needs_smtp: 'Set up the mail server below first.',
  approval: 'Approve new accounts', approval_p: 'New accounts wait for the operator before they can log in.', captcha: 'Human check',
  captcha_p: 'Sign-up, password reset and repeated failed logins need a proof of work (no third party).', domains: 'Allowed e-mail domains',
  domains_p: 'One a line; sign-up then requires an address at one of them. Empty: any.', default_plan: 'Plan for new accounts',
  default_plan_p: 'The level new accounts start on (no end date).', contact: 'Contact for buying a plan', contact_ph: 'sales@example.com, a URL, a WeChat id…',
  contact_help: 'Shown to users on the plans page.', smtp: 'Mail server (SMTP)', smtp_p: 'Sends e-mail confirmation and password reset links.',
  configured: 'Configured', not_configured: 'Not configured', smtp_host: 'Host', port: 'Port', security: 'Security', smtp_user: 'User name', smtp_pass: 'Password',
  keep_pass: 'Empty: keep the saved one.', smtp_from: 'From', test_to: 'Send a test to…', send_test: 'Send a test', test_sent: 'Test message sent',
  // platform
  platform: 'Platform', platform_p: "This platform's addresses and policy.", platform_link: 'Platform link', platform_link_p: 'Hosts and devices import this in YCode.',
  addresses: 'Addresses', signaling: 'Signaling', list_serial: 'Server list serial', server_key: 'Server key', policy: 'Policy',
  share_owner: 'Share codes need an owner', relay_owner: 'Relays need an owner',
  // errors
  err_credentials: 'That login and password do not match.', err_disabled: 'This account is disabled.', err_pending: 'This account waits for the operator’s approval.',
  err_unverified: 'Confirm your e-mail first.', err_rate: 'Too many tries. Wait a minute.', err_signup_off: 'Sign-up is closed.', err_invite: 'This invite is not valid any more.',
  err_login_taken: 'That login name is taken.', err_login_bad: 'A login name of 3 to 64 characters, no spaces.', err_pw_short: 'A password of 8 characters at least.',
  err_pw_mismatch: 'The two passwords differ.', err_old_pw: 'The current password is wrong.', err_name: 'That name cannot be used.', err_login: 'Log in first.',
  err_reauth: 'Log in again.', err_not_admin: 'This account cannot use the console.', err_not_found: 'Not found.', err_nothing: 'Nothing changed.',
  err_self: 'Not on your own account.', err_csrf: 'The page is stale: reload it.', err_origin: 'Refused: another site.', err_bad_request: 'That request was not understood.',
  err_network: 'The platform could not be reached.', err_captcha: 'The human check failed: try again.', err_email: 'Enter a valid e-mail address.',
  err_domain: 'Sign-up is limited to certain e-mail domains.', err_email_taken: 'That e-mail is used by another account.', err_token: 'This link has expired or was used.',
  err_mail_off: 'No mail server is set up.', err_mail_failed: 'The mail could not be sent.', err_free_plan: 'The free plan cannot be deleted.',
  err_plan_busy: 'Accounts are on this plan.', err_until: 'The end date is in the past.', err_no_plan: 'No such plan.',
  err_plan_limit: "Your plan's computer limit is reached.",
  err_link_gone: 'This request is gone: it expired (10 minutes) or was answered. Start again in YCode.',
}

type Key = keyof typeof en

const zh: Record<Key, string> = {
  regions: '地区', regions_p: '中转服务器所在的地区。给服务器输入的地区不在这里时会自动加进来；在这里补上两种语言的名字。', add_region: '添加地区', edit_region: '编辑地区', region_drawer_p: '代码不变；名字按用户的语言显示在控制台和用户页。', region_code_p: '小写字母、数字和横线（由输入生成）。', order: '排序', order_p: '小的在前。', no_regions: '还没有地区', no_regions_p: '在这里添加，或在添加中转服务器时直接输入。', delete_region_t: '删除这个地区？', delete_region_p: '从地区库里去掉。', delete_region_used: '还有服务器在这个地区（{nodes}）：先改掉它们的地区。', region_ph: 'tokyo、东京、ap-northeast…', region_p: '从地区库里选，或输入新的：会自动加进地区库。', node_plans: '可用套餐', node_plans_p: '哪些套餐的会话可以用这台服务器。一个都不勾：所有套餐。', all_plans: '所有套餐', nodes_search: '名字、编号、地区或地址', actions: '操作', err_region_used: '还有中转服务器在这个地区。', 
  subs_search: '账号、备注或来源', revoke_invite_t: '撤销这个邀请？', revoke_invite_p: '它的链接不再能用；已经用它注册的账号不受影响。', signup_default: '注册默认', err_plan_default: '新账号会用这个套餐：先在“注册”里换一个默认套餐。',
  groups: '用户组', groups_p: '把账号归成一组，一起提供定制套餐。', add_group: '添加用户组', edit_group: '编辑用户组', group_drawer_p: '成员用登录名或邮箱，一行一个。', members: '成员', members_p: '一行一个登录名或邮箱（逗号也行）。找不到的保存后会列出来。', members_n: '{n} 个成员', custom_plans: '定制套餐', no_groups: '还没有用户组', no_groups_p: '用户组可以把一个定制套餐提供给很多账号。', no_groups_yet: '还没有用户组（在“用户组”里添加）。', delete_group_t: '删除这个用户组？', delete_group_p: '指定它的套餐不再提供给它的成员；他们现有的套餐不变。', account_groups_p: '这些组的定制套餐会提供给这个账号。', plan_scope: '谁能看到', scope_public: '公开', scope_custom: '定制', scope_internal: '内部', scope_public_p: '在定价页和每个账号的套餐页上。', scope_custom_p: '只提供给下面指定的用户组和账号，显示在他们的套餐页上；别处都看不到。', scope_internal_p: '只在控制台里。', for_groups: '给这些用户组', for_accounts: '和这些账号', for_accounts_p: '一行一个登录名或邮箱。', not_found_logins: '没找到：{logins}', custom_for_them: '定制，给他的', custom_not_for: '定制，不是给他的', not_for_t: '这个定制套餐不是给这个账号的', not_for_p: '它指定的是别的账号和用户组。', assign_anyway: '仍然分配给这个账号', err_plan_not_for: '这个定制套餐不是给这个账号的。', offered_to_you: '为你提供', 
  audit_search: '谁、做了什么、对象或地址', pages: '分页', total_rows: '共 {n} 条', page_no: '页码', jump_to: '跳转', page_size: '每页条数', per_page: '每页 {n} 条', retry: '重试', 
  copy: '复制', copied: '已复制', save: '保存', cancel: '取消', confirm: '确定', create: '创建', edit: '编辑', delete: '删除',
  more: '更多', prev: '上一页', next: '下一页', yes: '是', no: '否', none: '无', all: '全部', now: '现在', of: '共', unlimited: '不限',
  loading_failed: '没能加载', nothing_found: '没有找到', view_all: '查看全部', back_home: '回到首页', back_login: '回到登录',
  ok_done: '完成', ok_saved: '已保存', ok_created: '已创建', ago_now: '刚刚', ago_min: '{n} 分钟前', ago_hour: '{n} 小时前', ago_day: '{n} 天前',
  online: '在线', offline: '离线', status: '状态', state: '状态', name: '名字', description: '说明', note: '备注', when: '时间', time: '时间',
  ip: 'IP', key: '密钥', code: '编号', host: '主机', region: '地区', period: '周期', source: '来源', by: '操作人', who: '谁', what: '做了什么', target: '对象',
  level: '级别', plan: '套餐', month: '月', months: '月数', months_short: '个月', free: '免费', speed: '速度', usage: '用量', relayed: '中转流量',
  language: '语言', footer_what: 'YCode 远程的信令和中转', notfound_t: '这里什么都没有', computer: '电脑', computers: '电脑',
  unnamed: '未命名的电脑', last_seen: '最后在线', expires: '到期', uses_left: '剩余次数', share_codes: '分享码', added: '加入时间',
  sessions: '会话', created: '创建时间', enrolled: '注册时间', owner: '所有者', number: '编号', disabled: '已停用', frozen: '已冻结',
  nav_overview: '概览', nav_computers: '电脑', nav_add: '添加电脑', nav_shares: '分享码', nav_plan: '套餐和用量', nav_nodes: '中转节点', pref_use: '使用', pref_chosen: '使用中', pref_choose: '使用', pref_auto: '自动', pref_auto_p: '按被连的电脑测到的选最近的，没有测量时选最空的。', pref_by_web: '网页', pref_by_computer: '电脑', pref_changed: '{when}由{who}改为 {name}', pref_changed_p: '账号的每台电脑从下一次连接起都跟着用它。只能在你的电脑上改：YCode 的 设置 › 设备与远程 › 使用的中转节点，或 ycode remote relay。不是你改的？在那里改回去。', pref_undo: '改回 {name}', pref_fallback_t: '{name} 现在接不了会话', pref_fallback_p: '它离线、满了，或已不在你的套餐里：这期间会话用自动选择的节点。你的选择保留着。', err_not_in_plan: '这个中转节点不在你的套餐里。',
  nodes_p: '直连不通时会话经过的中转服务器。你的套餐决定能用哪些；你的电脑会测出到每一个有多远。', in_plan: '在你的套餐里', not_in_plan: '不在你的套餐里', load: '负载', measured_by: '从 {name} 测得', no_measure: '还没有电脑测过：开着远程的电脑上的 YCode 每隔几分钟测一次。', no_answer: '无回应', loss: '丢包', no_nodes_user: '还没有中转服务器', tier: '档位', tier_p: '套餐写明包含哪些档位（空：standard）。', tiers: '中转节点档位', tiers_p: '用逗号分隔；空：全部档位。', all_tiers: '全部档位', edit_node: '编辑中转服务器', edit_node_p: '它的档位决定哪些套餐用它；进行中的会话不受影响。',
  nav_security: '安全', nav_settings: '设置', nav_console: '后台', nav_g_computers: '电脑', nav_g_account: '账号',
  nav_g_manage: '管理', nav_g_business: '运营', nav_g_infra: '基础设施', nav_g_settings: '设置', to_app: '我的账号', logout: '退出登录',
  open_app: '进入我的账号', login: '登录', signup: '注册', get_started: '开始使用',
  land_cap: 'YCode 远程', land_title: '在哪儿都能用上你的电脑。',
  land_lead: '这个平台帮你的设备找到你的电脑，并在两者之间中转端到端加密的会话。它看不到你在那边做什么。',
  land_t1: '平台已导入', land_t2: '这台电脑归你了',
  land_f1_t: '一个账号，管所有电脑', land_f1_p: '用一个码添加电脑，看哪些在线，不用了就移出账号。',
  land_f2_t: '端到端加密', land_f2_p: '会话在两个 YCode 之间加密，中转只转发密文，也放不进任何人。',
  land_f3_t: '可以自建', land_f3_p: '同一套平台到处能跑：一个二进制、一条命令。让 YCode 指向你自己的。',
  land_use_cap: '使用', land_use_t: '在 YCode 里使用这个平台', land_use_p: '每台电脑和设备上导入一次这个链接（设置 › 设备与远程）。',
  pricing_cap: '价格', pricing_t: '套餐', pricing_p: '中转流量记在拥有那台电脑的账号上，直连不计费。',
  feat_bytes: '每月中转 {n}', feat_bytes_unlimited: '中转流量不限', feat_kbps: '中转最高 {n}', feat_kbps_unlimited: '中转不限速',
  feat_hosts: '最多 {n} 台电脑', feat_hosts_unlimited: '电脑数不限', feat_e2e: '会话端到端加密', current_plan: '当前套餐',
  login_t: '欢迎回来', login_p: '登录你的账号', reauth_t: '再登录一次', reauth_p: '后台要求 12 小时内登录过。',
  f_login: '登录名', f_login_or_email: '登录名或邮箱', f_password: '密码', f_password2: '再输一次密码', f_name: '名字',
  f_email: '邮箱', f_email_opt: '邮箱（可选）', f_old_password: '当前密码', f_new_password: '新密码',
  forgot: '忘记了？', no_account: '还没有账号？', have_account: '已经有账号？', captcha_note: '浏览器会先做一个很快的人机验证。',
  checking: '正在验证…', unverified_t: '请先确认邮箱', unverified_p: '注册时我们给你发了一个确认链接。', resend: '再发一次', resent: '已发送，请查收。',
  signup_t: '创建账号', signup_closed: '这个平台不开放注册，请向运营者要账号。',
  signup_need_invite: '这个平台凭邀请注册：请打开你收到的邀请链接。', signup_invited: '你受到了邀请。选一个登录名和密码。',
  signup_open_desc: '选一个登录名和密码。', domains_only: '只接受 {d} 的邮箱。', email_verify_note: '我们会发一个链接来确认它。',
  pw_hint: '至少 8 个字符。', check_mail_t: '请查收邮件', check_mail_p: '我们给 {email} 发了一个链接，打开它确认你的账号。',
  pending_t: '等待审核', pending_p: '账号已经创建。新账号要运营者审核，通过后就能登录。',
  forgot_t: '重置密码', forgot_p: '我们会给你发一个设置新密码的链接。', forgot_sent: '如果有这个账号并且填了邮箱，链接已经发出。',
  send_link: '发送链接', reset_t: '设置新密码', reset_p: '你在其他地方的会话会退出。', reset_go: '设置密码',
  verifying: '正在确认邮箱…', verify_failed: '这个链接不能用', verified_pending: '邮箱已确认，还要等运营者审核你的账号。',
  hello: '你好，{name}', overview_p: '你的电脑、你的套餐，以及这一期的用量。', add_computer: '添加电脑',
  online_of_total: '在线 / 全部', this_period: '本期用量', until: '到 {d}', no_expiry: '不到期', free_level: '免费级',
  logins: '登录', logins_hint: '登录着的电脑和设备', your_computers: '你的电脑', your_computers_p: '这个账号拥有的主机。',
  no_computers: '还没有电脑', no_computers_p: '用一个码添加，一分钟就好。', usage_history: '中转流量', usage_history_p: '按计费周期',
  computers_p: '这个账号拥有的主机：在 YCode 里登录过或用码添加的。', rename: '改名', rename_t: '给这台电脑改名',
  rename_p: '这里和 YCode 里显示的名字。留空就用它的主机名。', remove: '移除', remove_t: '把这台电脑移出你的账号？',
  confirm_remove: '它的分享码会失效，它也会退出登录。之后可以用新的码再添加。',
  add_p: '在这里生成一个码，在那台电脑的 YCode 里输入：那边不用输密码。', by_code: '用码添加', by_login: '用密码登录',
  claim_t: '一次性的码', claim_p: '15 分钟内有效、只能用一次。电脑用了它就加入你的账号。', make_code: '生成码', new_code: '重新生成',
  expires_in: '剩余', waiting_host: '正在等那台电脑…', joined_t: '电脑已加入你的账号', joined_p: '在“电脑”里能看到它。',
  on_host: '在那台电脑上', on_host_p: '在 YCode 里按下面做。', claim_step1: '导入这个平台（设置 › 设备与远程 › 平台，或者命令行）：',
  claim_step2: '开启远程，在那里输入这个码，或者运行：', claim_step3: '几秒内电脑就会出现在这里。',
  login_way_t: '在那台电脑上登录', login_way_p: '也可以直接在那台电脑的 YCode 里用你的账号登录：',
  browser_way: '最简单：在那台电脑的 YCode 里，设置 › 设备与远程 › “在浏览器里登录”（或运行 ycode remote link），会打开本站，在这里允许即可。',
  link_t: '把这台电脑加到你的账号？', link_p: '一台电脑上的 YCode 请求加入你的账号。只有是你自己发起的才允许。',
  link_code: '核对 YCode 里显示的是同一个码', link_name: '电脑', link_from: '来自', link_asked: '请求时间',
  link_allow: '允许', link_deny: '拒绝', link_done_t: '已允许', link_done_p: '电脑几秒内加入你的账号，之后会出现在“电脑”里。',
  link_denied_t: '已拒绝', link_denied_p: '已告诉那台电脑不行。可以关掉这个页面了。', link_none: '这里没有要回答的请求：请打开 YCode 打开的那个页面。',
  shares_p: '你的电脑生成的、让设备配对用的码。这里只显示前一段，后面的部分平台本来就没有。',
  no_shares: '没有有效的分享码', no_shares_p: '在电脑的 YCode 里生成（设置 › 设备与远程）。', void: '作废',
  void_t: '作废这个分享码？', void_p: '设备不能再用它配对。',
  plan_usage: '套餐和用量', plan_usage_p: '你的套餐、这一期的用量，以及可选的套餐。', quota_out_t: '这一期的流量用完了',
  quota_out_p: '中转的会话会变慢，新的会话会被拒绝，直到下一期或升级套餐。', plans_available: '套餐',
  contact_to_buy: '要更换套餐，请联系运营者。', upgrade: '升级', switch: '更换', get_plan: '开通 {name}',
  contact_p: '套餐由运营者开通，请联系：', no_contact: '运营者还没有留下联系方式。', sub_history: '订阅记录',
  until_col: '到期', src_manual: '运营者', src_signup: '注册', src_expired: '到期', src_payment: '付款',
  security_t: '安全', security_p: '你在哪里登录着、你的浏览器、你的密码。', logins_t: '登录着的电脑和设备',
  logins_p: '让它退出，那边的会话就结束。', no_logins: '没有在任何地方登录', a_device: '一台设备', sign_out: '让它退出',
  signout_t: '让这次登录退出？', confirm_signout: '那边的会话会马上结束，要重新登录。', sessions_t: '网页会话', sessions_p: '登录着这个网站的浏览器。',
  sign_out_others: '让其他的退出', browser: '浏览器', last_used: '最后使用', this_one: '当前', password: '密码',
  password_p: '改密码会让其他浏览器退出，YCode 里的登录不受影响。', pw_change_hint: '至少 8 个字符。', change_password: '修改密码',
  settings_t: '设置', settings_p: '你的资料和语言。', profile: '资料', language_p: '这些页面的语言。',
  dashboard: '概览', dashboard_p: '平台现在的情况，每 10 秒刷新。', pending_n: '{n} 个账号等待审核', review: '去审核',
  s_hosts: '在线主机', s_hosts_p: '共注册 {n} 台', s_devices: '在线设备', s_devices_p: '登录着的客户端', s_sessions: '会话', s_sessions_p: '{n} 个中转分配',
  s_relayed: '今天中转', s_relayed_p: '已结束的会话（UTC）', s_accounts: '账号', s_accounts_p: '{n} 个待审核', s_paid: '付费账号', s_paid_p: '免费级以上的套餐',
  s_exhausted: '超出额度', s_exhausted_p: '正在被限速的账号', s_nodes: '中转节点', s_nodes_p: '在线', recent_calls: '最近的呼叫', no_calls: '没有呼叫',
  caller: '主叫', callee: '被叫', result: '结果', relay: '中转', duration: '时长',
  devices: '设备', devices_p: '在这个平台上注册过的每台主机。', devices_search: '编号、名字、主机名或所有者', disable: '停用', enable: '恢复',
  disable_dev_t: '停用这台主机？', disable_dev_p: '它登录会被拒绝，现在的连接马上断开。', reason: '原因', unfreeze: '解除冻结',
  clear_owner: '清掉所有者', clear_owner_t: '清掉它的所有者？', clear_owner_p: '它的分享码会失效，它也会退出那个账号。',
  record: '记录', model: '型号', serial: '序列号', key_gen: '密钥代数', cert_until: '证书到期', frozen_until: '冻结到',
  connection: '连接', since: '开始于', program: '程序', its_calls: '它的呼叫',
  accounts: '账号', accounts_p: '谁能登录、拥有主机、使用后台。', accounts_search: '登录名、名字、邮箱或 id', new_account: '新建账号',
  new_account_p: '运营者直接建的账号：不需要邀请、审核和邮箱验证。', can_console: '能使用后台', account: '账号',
  admin: '管理员', admins: '管理员', pending: '待审核', unverified: '邮箱未确认', approve: '通过', reject: '拒绝', reject_t: '拒绝这次注册？',
  reject_p: '这个账号会被删除。', set_plan: '设置套餐', set_plan_p: '账号马上换到这个套餐，从现在开始新的计费周期。',
  length: '时长', until_hint: '留空就是不到期。', note_ph: '订单号、原因…', reset_pw: '重置密码', reset_pw_t: '重置这个账号的密码？',
  reset_pw_p: '会生成一个临时密码，它的浏览器会退出。', mark_verified: '标记邮箱已确认', make_admin: '设为管理员', unadmin: '取消管理员',
  disable_acc_t: '停用这个账号？', disable_acc_p: '它在所有地方退出，也不能再登录。', delete_acc_t: '删除这个账号？',
  delete_acc_p: '它的主机会失去所有者，分享码失效。删除后不能恢复。', temp_pw: '临时密码只显示这一次',
  no_subs: '没有订阅变动', monthly: '每月流量',
  plans: '套餐', plans_p: '用户订阅的级别。级别 0 是每个账号都有的免费级。', new_plan: '新建套餐', edit_plan: '编辑套餐',
  plan_dialog_p: '流量、速度和电脑数；价格显示给用户（暂不接入支付，由运营者开通）。', monthly_gb: '每月 GB',
  speed_kbps: '中转 kbps', max_hosts: '最多电脑数', zero_unlimited: '0 为不限', prices: '价格', prices_p: '月数、币种、金额。',
  currency: '币种', amount: '金额', add_price: '加一个价格', public: '公开', public_p: '在给用户看的套餐里列出。', off: '下架',
  off_p: '不再出售；正在用的账号到期前照常。', hidden: '不公开', delete_plan_t: '删除这个套餐？', delete_plan_p: '只有没有账号在用的套餐能删。',
  subscriptions: '订阅记录', subscriptions_p: '每个账号套餐的每次变动。',
  invites: '邀请', invites_p: '注册链接，凭邀请注册时用。', invite_link: '邀请链接只显示这一次', new_invite: '新建邀请',
  uses: '次数', valid_days: '有效天数（0 永不过期）', make_link: '生成链接', no_invites: '没有邀请', left: '剩余', expired: '已过期', revoke: '作废',
  servers: '服务器', servers_p: '这台服务器，以及替它中转会话的中转节点。', add_node: '添加中转节点',
  add_node_p: '一台专门中转会话的机器：用令牌加入，平台把呼叫分配给它。', node_made: '中转节点已创建',
  node_made_p: '加入令牌只显示这一次，在那台机器上运行下面的命令。', join_token: '加入令牌', run_on_node: '在节点上运行',
  run_on_node_p: '把 --public 换成它的公网地址；有正式证书时用 --cert/--key。',
  regen_node: '重新生成安装命令', regen_node_t: '重新生成安装命令？', regen_node_p: '新的加入令牌：旧命令作废。用新命令安装这个节点。', regen_node_online_p: '这个节点现在在线：它的连接会断开，旧令牌作废。要用新命令重装（在那台机器上运行新的那一行，会替换原来的服务）。', install_linux: 'Linux 服务', install_manual: '手动', install_linux_p: '在那台机器上以 root 运行：从本平台装成 systemd 服务并加入（公网地址自己探测）。放开 TCP 443 和 UDP 3478（公网 IP 和平台不同时，UDP 3478 也应答电脑的 NAT 探测）。', install_docker_p: '把 YCP_PUBLIC 换成它的公网地址。令牌经环境变量交给它，不留在它运行的命令行里。', this_server: '这台服务器', this_server_p: '它自己也中转会话。',
  udp_relay: 'UDP 中转', ws_relay: 'WS 中转', capacity: '容量', nodes_only: '只用节点', node_endpoint: '节点接入地址', no_nodes: '没有中转节点',
  no_nodes_p: '添加节点，让会话离用户更近，或者给这台服务器分担负载。', delete_node_t: '删除这个中转节点？',
  delete_node_p: '它的令牌失效，连接会断开。',
  calls: '呼叫', calls_p: '最近的呼叫记录。', calls_search: '一个编号', audit: '审计日志', audit_p: '后台做过的改动。', no_audit: '还没有记录',
  registration: '注册', registration_p: '谁能注册、怎么注册；发信服务器。', signup_rules: '注册规则', signup_rules_p: '新账号怎么来。',
  signup_mode: '注册方式', signup_off: '关闭', signup_invite: '凭邀请', signup_open: '开放', email_verify: '验证邮箱',
  email_verify_p: '新账号要先通过邮件里的链接确认邮箱，才能登录。', needs_smtp: '先在下面配置发信服务器。',
  approval: '审核新账号', approval_p: '新账号要等运营者通过才能登录。', captcha: '人机验证',
  captcha_p: '注册、找回密码以及多次登录失败后，要做工作量证明（不用第三方服务）。', domains: '允许的邮箱域名',
  domains_p: '每行一个；设置后注册必须用这些域名的邮箱。留空为不限。', default_plan: '新账号的套餐',
  default_plan_p: '新账号开始时的级别（不到期）。', contact: '购买套餐的联系方式', contact_ph: 'sales@example.com、一个网址、微信号…',
  contact_help: '在用户的套餐页面显示。', smtp: '发信服务器（SMTP）', smtp_p: '发送邮箱确认和重置密码的链接。',
  configured: '已配置', not_configured: '未配置', smtp_host: '主机', port: '端口', security: '加密', smtp_user: '用户名', smtp_pass: '密码',
  keep_pass: '留空则保留已保存的密码。', smtp_from: '发件人', test_to: '测试邮件发给…', send_test: '发测试邮件', test_sent: '测试邮件已发出',
  platform: '平台', platform_p: '这个平台的地址和策略。', platform_link: '平台链接', platform_link_p: '主机和设备在 YCode 里导入它。',
  addresses: '地址', signaling: '信令', list_serial: '服务器列表序号', server_key: '服务器公钥', policy: '策略',
  share_owner: '分享码要有所有者', relay_owner: '中转要有所有者',
  err_credentials: '登录名和密码对不上。', err_disabled: '这个账号已停用。', err_pending: '这个账号在等运营者审核。',
  err_unverified: '请先确认邮箱。', err_rate: '试得太多了，等一分钟。', err_signup_off: '注册已关闭。', err_invite: '这个邀请已经不能用了。',
  err_login_taken: '这个登录名已经有人用了。', err_login_bad: '登录名要 3 到 64 个字符，不能有空格。', err_pw_short: '密码至少 8 个字符。',
  err_pw_mismatch: '两次输入的密码不一样。', err_old_pw: '当前密码不对。', err_name: '这个名字不能用。', err_login: '请先登录。',
  err_reauth: '请再登录一次。', err_not_admin: '这个账号不能使用后台。', err_not_found: '找不到。', err_nothing: '没有改动。',
  err_self: '不能对自己的账号这样做。', err_csrf: '页面过期了，请刷新。', err_origin: '拒绝：来自别的网站。', err_bad_request: '请求看不懂。',
  err_network: '连不上平台。', err_captcha: '人机验证没通过，请再试一次。', err_email: '请输入有效的邮箱地址。',
  err_domain: '注册只接受指定域名的邮箱。', err_email_taken: '这个邮箱已经被别的账号用了。', err_token: '这个链接已过期或已用过。',
  err_mail_off: '还没有配置发信服务器。', err_mail_failed: '邮件没能发出。', err_free_plan: '免费套餐不能删除。',
  err_plan_busy: '还有账号在用这个套餐。', err_until: '到期时间已经过去了。', err_no_plan: '没有这个套餐。',
  err_plan_limit: '已经达到你的套餐的电脑数上限。',
  err_link_gone: '这个请求已经没有了：过期了（10 分钟）或已经回答过。请在 YCode 里重新发起。',
}

export type Lang = 'en' | 'zh'
const dicts: Record<Lang, Record<Key, string>> = { en, zh }

function initial(): Lang {
  let l: Lang = navigator.language.toLowerCase().startsWith('zh') ? 'zh' : 'en'
  try {
    const s = localStorage.getItem('lang')
    if (s === 'en' || s === 'zh') l = s
  } catch { /* (no storage: the browser's language) */ }
  setApiLang(l)
  document.documentElement.lang = l === 'zh' ? 'zh-CN' : 'en'
  return l
}

type T = (k: Key | string, vars?: Record<string, string | number>) => string
const Ctx = createContext<{ lang: Lang; setLang: (l: Lang) => void; t: T }>(null!)

export function LangProvider({ children }: { children: ReactNode }) {
  const [lang, set] = useState<Lang>(initial)
  const setLang = (l: Lang) => {
    set(l)
    setApiLang(l)
    try { localStorage.setItem('lang', l) } catch { /* (kept for this visit only) */ }
    document.documentElement.lang = l === 'zh' ? 'zh-CN' : 'en'
  }
  const t: T = (k, vars) => {
    let s = (dicts[lang] as Record<string, string>)[k] ?? (en as Record<string, string>)[k] ?? k
    if (vars) for (const [n, v] of Object.entries(vars)) s = s.replace(`{${n}}`, String(v))
    return s
  }
  return <Ctx.Provider value={{ lang, setLang, t }}>{children}</Ctx.Provider>
}

export const useI18n = () => useContext(Ctx)
