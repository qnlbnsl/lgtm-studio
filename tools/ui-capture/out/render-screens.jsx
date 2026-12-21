<Frame name={"Sign in"} x={600} y={0} w={1280} h={800} bg="#f7f9f5" overflow="hidden">
<Frame name={"body"} x={0} y={0} w={1280} h={800} bg="#f7f9f5" overflow="hidden">
<Frame name={"main.auth uic1"} x={0} y={0} w={1280} h={800} overflow="hidden" flex="col" gap={16} pt={24} pr={16} pb={40} pl={16} justify="center" items="center">
<Frame name={"div.auth-card"} w={384} h={302.95} bg="#ffffff" stroke="#dbe3d8" strokeAlign="inside" strokeWidth={1} rounded={12} shadow="0 4 12 0 #16301c1a, 0 16 48 0 #16301c29">
<Frame name={"div.auth-brand"} x={29} y={29} w={326} h={43.84}>
<Frame name={"span.auth-mark"} x={0} y={1.92} w={40} h={40} bg="#1d6843" rounded={10} shadow="inset 0 -2 0 0 #15231b29">
<Text name={"LG"} x={10.67} y={7.34} textAutoResize="width" font="JetBrains Mono" size={17} weight={700} lineHeight={24.65} color="#ffffff" letterSpacing={-0.68}>{"LG"}</Text>
</Frame>
<Text name={"LGTM Studio"} x={52} y={-0.5} textAutoResize="width" font="Inter" size={20} weight={600} lineHeight={23} color="#15231b" letterSpacing={-0.5}>{"LGTM Studio"}</Text>
<Text name={"Sign in to the service o…"} x={52} y={24.57} textAutoResize="width" font="Inter" size={13} weight={400} lineHeight={18.85} color="#55645a">{"Sign in to the service on Workstation"}</Text>
</Frame>
<Text name={"Password"} x={29} y={88.64} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#55645a">{"Password"}</Text>
<Instance of="TextField" name={"TextField"} Size="Large" State="Focused" Value={""} x={29} y={111.23} w={326} h={34} />
<Frame name={"button.icon-btn"} x={324} y={114.23} w={28} h={28} rounded={5}>
<Frame name={"icon"} w={15} h={15} x={6.5} y={6.5}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><path d="M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0"></path><circle cx="12" cy="12" r="3"></circle></g></svg></Frame>
</Frame>
<Text name={"The one password set on …"} x={29} y={150.03} textAutoResize="width" font="Inter" size={12} weight={400} lineHeight={17.4} color="#55645a">{"The one password set on the service as"}</Text>
<Text name={"LGTM_WEB_PASSWORD"} x={29} y={168.65} textAutoResize="width" font="JetBrains Mono" size={11} weight={400} lineHeight={15.95} color="#55645a">{"LGTM_WEB_PASSWORD"}</Text>
<Text name={"."} x={148} y={167.42} textAutoResize="width" font="Inter" size={12} weight={400} lineHeight={17.4} color="#55645a">{"."}</Text>
<Instance of="Button" name={"Button"} Kind="Primary" Size="Large" State="Disabled" Label={"Sign in"} x={29} y={201.56} w={326} h={34} />
<Frame name={"div.auth-foot"} x={29} y={251.56} w={326} h={30.39} stroke="#dbe3d8" strokeAlign="inside" strokeWeights={{ top: 1, right: 0, bottom: 0, left: 0 }}>
<Frame name={"span.auth-conn"} x={0} y={13} w={119} h={17.39} flex="row" gap={7} pt={0} pr={0} pb={0} pl={0} justify="start" items="center">
<Frame name={"i.dot.working"} w={8} h={8} bg="#1f7446" rounded={4}>

</Frame>
<Text name={"Service reachable"} textAutoResize="width" font="Inter" size={12} weight={400} lineHeight={17.4} color="#55645a">{"Service reachable"}</Text>
</Frame>
<Frame name={"button.link.mono"} x={249} y={13.72} w={77} h={15.94}>
<Text name={"Sample data"} x={0} y={-0.98} textAutoResize="width" font="JetBrains Mono" size={11} weight={500} lineHeight={15.95} color="#5f6a63">{"Sample data"}</Text>
</Frame>
</Frame>
</Frame>
</Frame>
</Frame>
</Frame>
<Frame name={"Settings"} x={1960} y={0} w={1280} h={800} bg="#f7f9f5" overflow="hidden">
<Frame name={"body"} x={0} y={0} w={1280} h={800} bg="#f7f9f5" overflow="hidden">
<Frame name={"aside.sidebar"} x={0} y={0} w={264} h={800} bg="#edf1ea">
<Frame name={"div.side-head"} x={0} y={0} w={263} h={44} flex="row" gap={8} pt={0} pr={8} pb={0} pl={14} justify="start" items="center">
<Frame name={"a.brand"} w={205} h={22} flex="row" gap={8} pt={0} pr={0} pb={0} pl={0} justify="start" items="start">
<Frame name={"span.brand-mark"} w={22} h={22} bg="#1d6843" rounded={6}>
<Text name={"LG"} x={4.44} y={2.06} textAutoResize="width" font="JetBrains Mono" size={11} weight={700} lineHeight={15.95} color="#ffffff" letterSpacing={-0.44}>{"LG"}</Text>
</Frame>
<Text name={"LGTM Studio"} textAutoResize="width" font="Inter" size={15} weight={600} lineHeight={21.75} color="#15231b" letterSpacing={-0.3}>{"LGTM Studio"}</Text>
</Frame>
<Frame name={"button.icon-btn.not-phone"} w={28} h={28} rounded={5}>
<Frame name={"icon"} w={16} h={16} x={6} y={6}><svg width="16" height="16" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.6666666666666666)"><rect width="18" height="18" x="3" y="3" rx="2"></rect><path d="M9 3v18"></path></g></svg></Frame>
</Frame>
</Frame>
<Frame name={"a.nav-item"} x={8} y={44} w={247} h={30} rounded={5}>
<Frame name={"icon"} w={15} h={15} x={8} y={7.5}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><path d="M15 21v-8a1 1 0 0 0-1-1h-4a1 1 0 0 0-1 1v8"></path><path d="M3 10a2 2 0 0 1 .709-1.528l7-5.999a2 2 0 0 1 2.582 0l7 5.999A2 2 0 0 1 21 10v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"></path></g></svg></Frame>
<Frame name={"span.truncate"} x={31} y={5.58} w={38} h={18.84} overflow="hidden">
<Text name={"Home"} x={0} y={-0.43} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Home"}</Text>
</Frame>
<Frame name={"span.count.warn"} x={221} y={6} w={18} h={18} bg="#fcf1d9" rounded={9}>
<Text name={"7"} x={5.5} y={0.06} textAutoResize="width" font="Inter" size={11} weight={600} lineHeight={15.95} color="#8f5600">{"7"}</Text>
</Frame>
</Frame>
<Frame name={"button.nav-item"} x={8} y={76} w={247} h={30} rounded={5}>
<Frame name={"icon"} w={15} h={15} x={8} y={7.5}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><circle cx="11" cy="11" r="8"></circle><path d="m21 21-4.3-4.3"></path></g></svg></Frame>
<Frame name={"span.truncate"} x={31} y={5.58} w={128} h={18.84} overflow="hidden">
<Text name={"Find project or agent"} x={0} y={-0.43} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Find project or agent"}</Text>
</Frame>
<Frame name={"kbd"} x={197} y={6} w={42} h={18} bg="#ffffff" stroke="#dbe3d8" strokeAlign="inside" strokeWeights={{ top: 1, right: 1, bottom: 2, left: 1 }} rounded={4} flex="row" gap={2} pt={1} pr={6} pb={2} pl={6} justify="start" items="start">
<Text name={"Ctrl"} textAutoResize="width" font="Inter" size={11} weight={500} lineHeight={15.95} color="#55645a">{"Ctrl"}</Text>
<Text name={"K"} textAutoResize="width" font="Inter" size={11} weight={500} lineHeight={15.95} color="#55645a">{"K"}</Text>
</Frame>
</Frame>
<Frame name={"button.nav-item"} x={8} y={108} w={247} h={30} rounded={5}>
<Frame name={"icon"} w={15} h={15} x={8} y={7.5}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><path d="m7 11 2-2-2-2"></path><path d="M11 13h4"></path><rect width="18" height="18" x="3" y="3" rx="2" ry="2"></rect></g></svg></Frame>
<Frame name={"span.truncate"} x={31} y={5.58} w={53} h={18.84} overflow="hidden">
<Text name={"Terminal"} x={0} y={-0.43} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Terminal"}</Text>
</Frame>
<Frame name={"kbd"} x={201} y={6} w={38} h={18} bg="#ffffff" stroke="#dbe3d8" strokeAlign="inside" strokeWeights={{ top: 1, right: 1, bottom: 2, left: 1 }} rounded={4} flex="row" gap={2} pt={1} pr={6} pb={2} pl={6} justify="start" items="start">
<Text name={"Ctrl `"} textAutoResize="width" font="Inter" size={11} weight={500} lineHeight={15.95} color="#55645a">{"Ctrl `"}</Text>
</Frame>
</Frame>
<Frame name={"div.side-scroll"} x={0} y={146} w={263} h={511} overflow="hidden">
<Frame name={"div.side-label"} x={8} y={4} w={247} h={28}>
<Text name={"REPOSITORIES"} x={8} y={5.06} textAutoResize="width" font="Inter" size={11} weight={600} lineHeight={15.95} color="#5f6a63" letterSpacing={0.44}>{"REPOSITORIES"}</Text>
<Frame name={"icon"} w={14} h={14} x={173} y={7}><svg width="14" height="14" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5833333333333334)"><path d="M9 3H5a2 2 0 0 0-2 2v4m6-6h10a2 2 0 0 1 2 2v4M9 3v18m0 0h10a2 2 0 0 0 2-2V9M9 21H5a2 2 0 0 1-2-2V9m0 0h18"></path></g></svg></Frame>
<Frame name={"button.icon-btn.sm"} x={195} y={3} w={22} h={22} rounded={5}>
<Frame name={"icon"} w={13} h={13} x={4.5} y={4.5}><svg width="13" height="13" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5416666666666666)"><polygon points="22 3 2 3 10 12.46 10 19 14 21 14 12.46 22 3"></polygon></g></svg></Frame>
</Frame>
<Frame name={"button.icon-btn.sm"} x={221} y={3} w={22} h={22} rounded={5}>
<Frame name={"icon"} w={14} h={14} x={4} y={4}><svg width="14" height="14" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5833333333333334)"><path d="M5 12h14"></path><path d="M12 5v14"></path></g></svg></Frame>
</Frame>
</Frame>
<Frame name={"div.tree-row.repo"} x={8} y={32} w={247} h={30} rounded={5} flex="row" gap={4} pt={2} pr={6} pb={2} pl={4} justify="start" items="center">
<Frame name={"button.twist"} w={20} h={20} rounded={4}>
<Frame name={"icon"} w={13} h={13} x={3.5} y={3.5}><svg width="13" height="13" fill="none" stroke="#5f6a63" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5416666666666666)"><path d="m9 18 6-6-6-6"></path></g></svg></Frame>
</Frame>
<Frame name={"a"} w={201} h={26} flex="row" gap={7} pt={0} pr={0} pb={0} pl={0} justify="start" items="center">
<Frame name={"icon"} w={14} h={14}><svg width="14" height="14" fill="none" stroke="#5f6a63" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5833333333333334)"><path d="M9 20H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H20a2 2 0 0 1 2 2v5"></path><circle cx="13" cy="12" r="2"></circle><path d="M18 19c-2.8 0-5-2.2-5-5v8"></path><circle cx="20" cy="19" r="2"></circle></g></svg></Frame>
<Text name={"lgtm-studio"} textAutoResize="width" font="JetBrains Mono" size={12} weight={500} lineHeight={17.4} color="#55645a">{"lgtm-studio"}</Text>
</Frame>
<Frame name={"span.dot.working"} w={8} h={8} bg="#1f7446" rounded={4} shadow="0 0 0 0 #1f74468c">

</Frame>
</Frame>
<Frame name={"a"} x={50} y={64} w={199} h={26} flex="row" gap={7} pt={0} pr={0} pb={0} pl={0} justify="start" items="center">
<Frame name={"span.avatar.sm"} w={20} h={20} bg="#f0f4ee" stroke="#dbe3d8" strokeAlign="inside" strokeWidth={1} rounded={5}>
<Frame name={"icon"} w={12} h={12} x={4} y={4}><svg width="12" height="12" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5)"><rect x="16" y="16" width="6" height="6" rx="1"></rect><rect x="2" y="16" width="6" height="6" rx="1"></rect><rect x="9" y="2" width="6" height="6" rx="1"></rect><path d="M5 16v-3a1 1 0 0 1 1-1h12a1 1 0 0 1 1 1v3"></path><path d="M12 12V8"></path></g></svg></Frame>
<Frame name={"i.dot.idle"} x={13} y={13} w={9} h={9} bg="#ffffff" stroke="#5f6a63" strokeAlign="inside" strokeWidth={1} rounded={4.5} shadow="0 0 0 2 #ffffff">

</Frame>
</Frame>
<Text name={"Repository agent"} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#55645a">{"Repository agent"}</Text>
</Frame>
<Frame name={"div.tree-row.project"} x={8} y={92} w={247} h={30} rounded={5}>
<Frame name={"button.twist"} x={18} y={5} w={20} h={20} rounded={4}>
<Frame name={"icon"} w={13} h={13} x={3.5} y={3.5}><svg width="13" height="13" fill="none" stroke="#5f6a63" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5416666666666666)"><path d="m9 18 6-6-6-6"></path></g></svg></Frame>
</Frame>
<Text name={"Agent console"} x={42} y={6.1} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#55645a">{"Agent console"}</Text>
<Frame name={"span.dot.working"} x={216} y={11} w={8} h={8} bg="#1f7446" rounded={4} shadow="0 0 0 0 #1f74468c">

</Frame>
<Text name={"4"} x={234} y={6.06} textAutoResize="width" font="Inter" size={11} weight={500} lineHeight={15.95} color="#8f5600">{"4"}</Text>
</Frame>
<Frame name={"div.tree-row.agent"} x={8} y={122} w={247} h={30} rounded={5} flex="row" gap={10} pt={2} pr={6} pb={2} pl={32} justify="end" items="center">
<Frame name={"a"} w={119} h={26} flex="row" gap={7} pt={0} pr={0} pb={0} pl={0} justify="start" items="center">
<Frame name={"span.avatar.sm"} w={20} h={20} bg="#e0efe4" rounded={5}>
<Frame name={"icon"} w={12} h={12} x={4} y={4}><svg width="12" height="12" fill="none" stroke="#1d6843" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5)"><path d="M11.562 3.266a.5.5 0 0 1 .876 0L15.39 8.87a1 1 0 0 0 1.516.294L21.183 5.5a.5.5 0 0 1 .798.519l-2.834 10.246a1 1 0 0 1-.956.734H5.81a1 1 0 0 1-.957-.734L2.02 6.02a.5.5 0 0 1 .798-.519l4.276 3.664a1 1 0 0 0 1.516-.294z"></path><path d="M5 21h14"></path></g></svg></Frame>
<Frame name={"i.dot.waiting"} x={13} y={13} w={9} h={9} bg="#8f5600" rounded={4.5} shadow="0 0 0 2 #ffffff">

</Frame>
</Frame>
<Text name={"Project lead"} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#55645a">{"Project lead"}</Text>
</Frame>
<Text name={"4 requests"} textAutoResize="width" font="Inter" size={11} weight={500} lineHeight={15.95} color="#8f5600">{"4 requests"}</Text>
</Frame>
<Frame name={"div.tree-row.team"} x={8} y={152} w={247} h={30} rounded={5} flex="row" gap={4} pt={2} pr={6} pb={2} pl={32} justify="start" items="center">
<Frame name={"button.twist"} w={20} h={20} rounded={4}>
<Frame name={"icon"} w={13} h={13} x={3.5} y={3.5}><svg width="13" height="13" fill="none" stroke="#5f6a63" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5416666666666666)"><path d="m9 18 6-6-6-6"></path></g></svg></Frame>
</Frame>
<Frame name={"a"} w={173} h={26} flex="row" gap={7} pt={0} pr={0} pb={0} pl={0} justify="start" items="center">
<Frame name={"icon"} w={13} h={13}><svg width="13" height="13" fill="none" stroke="#5f6a63" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5416666666666666)"><path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"></path><circle cx="9" cy="7" r="4"></circle><path d="M22 21v-2a4 4 0 0 0-3-3.87"></path><path d="M16 3.13a4 4 0 0 1 0 7.75"></path></g></svg></Frame>
<Text name={"Build team · Shell"} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#55645a">{"Build team · Shell"}</Text>
</Frame>
<Frame name={"span.dot.working"} w={8} h={8} bg="#1f7446" rounded={4} shadow="0 0 0 0 #1f74468c">

</Frame>
</Frame>
<Frame name={"div.tree-row.agent"} x={8} y={182} w={247} h={30} rounded={5} flex="row" gap={10} pt={2} pr={6} pb={2} pl={46} justify="end" items="center">
<Frame name={"a"} w={113} h={26} flex="row" gap={7} pt={0} pr={0} pb={0} pl={0} justify="start" items="center">
<Frame name={"span.avatar.sm"} w={20} h={20} bg="#f0f4ee" stroke="#dbe3d8" strokeAlign="inside" strokeWidth={1} rounded={5}>
<Frame name={"icon"} w={12} h={12} x={4} y={4}><svg width="12" height="12" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5)"><path d="M4 15s1-1 4-1 5 2 8 2 4-1 4-1V3s-1 1-4 1-5-2-8-2-4 1-4 1z"></path><line x1="4" x2="4" y1="22" y2="15"></line></g></svg></Frame>
<Frame name={"i.dot.waiting"} x={13} y={13} w={9} h={9} bg="#8f5600" rounded={4.5} shadow="0 0 0 2 #ffffff">

</Frame>
</Frame>
<Text name={"Build lead"} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#55645a">{"Build lead"}</Text>
</Frame>
<Text name={"Question"} textAutoResize="width" font="Inter" size={11} weight={500} lineHeight={15.95} color="#8f5600">{"Question"}</Text>
</Frame>
<Frame name={"a"} x={78} y={214} w={171} h={26} flex="row" gap={7} pt={0} pr={0} pb={0} pl={0} justify="start" items="center">
<Frame name={"span.avatar.sm"} w={20} h={20} bg="#f0f4ee" stroke="#dbe3d8" strokeAlign="inside" strokeWidth={1} rounded={5}>
<Frame name={"icon"} w={12} h={12} x={4} y={4}><svg width="12" height="12" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5)"><path d="m15 12-8.373 8.373a1 1 0 1 1-3-3L12 9"></path><path d="m18 15 4-4"></path><path d="m21.5 11.5-1.914-1.914A2 2 0 0 1 19 8.172V7l-2.26-2.26a6 6 0 0 0-4.202-1.756L9 2.96l.92.82A6.18 6.18 0 0 1 12 8.4V10l2 2h1.172a2 2 0 0 1 1.414.586L18.5 14.5"></path></g></svg></Frame>
<Frame name={"i.dot.working"} x={13} y={13} w={9} h={9} bg="#1f7446" rounded={4.5} shadow="0 0 0 2 #ffffff">

</Frame>
</Frame>
<Text name={"Builder 1"} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#55645a">{"Builder 1"}</Text>
</Frame>
<Frame name={"div.tree-row.agent"} x={8} y={242} w={247} h={30} rounded={5} flex="row" gap={10} pt={2} pr={6} pb={2} pl={46} justify="end" items="center">
<Frame name={"a"} w={113} h={26} flex="row" gap={7} pt={0} pr={0} pb={0} pl={0} justify="start" items="center">
<Frame name={"span.avatar.sm"} w={20} h={20} bg="#f0f4ee" stroke="#dbe3d8" strokeAlign="inside" strokeWidth={1} rounded={5}>
<Frame name={"icon"} w={12} h={12} x={4} y={4}><svg width="12" height="12" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5)"><path d="m15 12-8.373 8.373a1 1 0 1 1-3-3L12 9"></path><path d="m18 15 4-4"></path><path d="m21.5 11.5-1.914-1.914A2 2 0 0 1 19 8.172V7l-2.26-2.26a6 6 0 0 0-4.202-1.756L9 2.96l.92.82A6.18 6.18 0 0 1 12 8.4V10l2 2h1.172a2 2 0 0 1 1.414.586L18.5 14.5"></path></g></svg></Frame>
<Frame name={"i.dot.waiting"} x={13} y={13} w={9} h={9} bg="#8f5600" rounded={4.5} shadow="0 0 0 2 #ffffff">

</Frame>
</Frame>
<Text name={"Builder 2"} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#55645a">{"Builder 2"}</Text>
</Frame>
<Text name={"Approval"} textAutoResize="width" font="Inter" size={11} weight={500} lineHeight={15.95} color="#8f5600">{"Approval"}</Text>
</Frame>
<Frame name={"a"} x={78} y={274} w={171} h={26} flex="row" gap={7} pt={0} pr={0} pb={0} pl={0} justify="start" items="center">
<Frame name={"span.avatar.sm"} w={20} h={20} bg="#f0f4ee" stroke="#dbe3d8" strokeAlign="inside" strokeWidth={1} rounded={5}>
<Frame name={"icon"} w={12} h={12} x={4} y={4}><svg width="12" height="12" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5)"><path d="M21 7 6.82 21.18a2.83 2.83 0 0 1-3.99-.01a2.83 2.83 0 0 1 0-4L17 3"></path><path d="m16 2 6 6"></path><path d="M12 16H4"></path></g></svg></Frame>
<Frame name={"i.dot.idle"} x={13} y={13} w={9} h={9} bg="#ffffff" stroke="#5f6a63" strokeAlign="inside" strokeWidth={1} rounded={4.5} shadow="0 0 0 2 #ffffff">

</Frame>
</Frame>
<Text name={"Test runner"} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#55645a">{"Test runner"}</Text>
</Frame>
<Frame name={"pseudo::before"} x={49} y={184} w={1} h={116} bg="#dbe3d8">

</Frame>
<Frame name={"div.tree-row.team"} x={8} y={302} w={247} h={30} rounded={5}>
<Frame name={"button.twist"} x={32} y={5} w={20} h={20} rounded={4}>
<Frame name={"icon"} w={13} h={13} x={3.5} y={3.5}><svg width="13" height="13" fill="none" stroke="#5f6a63" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5416666666666666)"><path d="m9 18 6-6-6-6"></path></g></svg></Frame>
</Frame>
<Frame name={"a"} x={56} y={2} w={156} h={26} flex="row" gap={7} pt={0} pr={0} pb={0} pl={0} justify="start" items="center">
<Frame name={"icon"} w={13} h={13}><svg width="13" height="13" fill="none" stroke="#5f6a63" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5416666666666666)"><path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"></path><circle cx="9" cy="7" r="4"></circle><path d="M22 21v-2a4 4 0 0 0-3-3.87"></path><path d="M16 3.13a4 4 0 0 1 0 7.75"></path></g></svg></Frame>
<Text name={"Build team · Threads"} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#55645a">{"Build team · Threads"}</Text>
</Frame>
<Frame name={"span.dot.working"} x={216} y={11} w={8} h={8} bg="#1f7446" rounded={4} shadow="0 0 0 0 #1f74468c">

</Frame>
<Text name={"1"} x={234} y={6.06} textAutoResize="width" font="Inter" size={11} weight={500} lineHeight={15.95} color="#8f5600">{"1"}</Text>
</Frame>
<Frame name={"div.tree-row.team"} x={8} y={332} w={247} h={30} rounded={5}>
<Frame name={"button.twist"} x={32} y={5} w={20} h={20} rounded={4}>
<Frame name={"icon"} w={13} h={13} x={3.5} y={3.5}><svg width="13" height="13" fill="none" stroke="#5f6a63" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5416666666666666)"><path d="m9 18 6-6-6-6"></path></g></svg></Frame>
</Frame>
<Frame name={"a"} x={56} y={2} w={156} h={26} flex="row" gap={7} pt={0} pr={0} pb={0} pl={0} justify="start" items="center">
<Frame name={"icon"} w={13} h={13}><svg width="13" height="13" fill="none" stroke="#5f6a63" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5416666666666666)"><path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"></path><circle cx="9" cy="7" r="4"></circle><path d="M22 21v-2a4 4 0 0 0-3-3.87"></path><path d="M16 3.13a4 4 0 0 1 0 7.75"></path></g></svg></Frame>
<Text name={"Review team"} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#55645a">{"Review team"}</Text>
</Frame>
<Frame name={"span.dot.working"} x={216} y={11} w={8} h={8} bg="#1f7446" rounded={4} shadow="0 0 0 0 #1f74468c">

</Frame>
<Text name={"1"} x={234} y={6.06} textAutoResize="width" font="Inter" size={11} weight={500} lineHeight={15.95} color="#8f5600">{"1"}</Text>
</Frame>
<Frame name={"pseudo::before"} x={35} y={124} w={1} h={236} bg="#dbe3d8">

</Frame>
<Frame name={"div.tree-row.project"} x={8} y={362} w={247} h={30} rounded={5}>
<Frame name={"button.twist"} x={18} y={5} w={20} h={20} rounded={4}>
<Frame name={"icon"} w={13} h={13} x={3.5} y={3.5}><svg width="13" height="13" fill="none" stroke="#5f6a63" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5416666666666666)"><path d="m9 18 6-6-6-6"></path></g></svg></Frame>
</Frame>
<Text name={"Standing permission rule…"} x={42} y={6.1} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#55645a">{"Standing permission rules"}</Text>
<Frame name={"span.dot.working"} x={216} y={11} w={8} h={8} bg="#1f7446" rounded={4} shadow="0 0 0 0 #1f74468c">

</Frame>
<Text name={"1"} x={234} y={6.06} textAutoResize="width" font="Inter" size={11} weight={500} lineHeight={15.95} color="#8f5600">{"1"}</Text>
</Frame>
<Frame name={"div.tree-row.project"} x={8} y={392} w={247} h={30} rounded={5}>
<Frame name={"button.twist"} x={18} y={5} w={20} h={20} rounded={4}>
<Frame name={"icon"} w={13} h={13} x={3.5} y={3.5}><svg width="13" height="13" fill="none" stroke="#5f6a63" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5416666666666666)"><path d="m9 18 6-6-6-6"></path></g></svg></Frame>
</Frame>
<Text name={"Phone companion"} x={42} y={6.1} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#55645a">{"Phone companion"}</Text>
<Text name={"Design"} x={204} y={6.06} textAutoResize="width" font="Inter" size={11} weight={400} lineHeight={15.95} color="#5f6a63">{"Design"}</Text>
</Frame>
<Frame name={"div.tree-row.project"} x={8} y={422} w={247} h={30} rounded={5}>
<Frame name={"button.twist"} x={18} y={5} w={20} h={20} rounded={4}>
<Frame name={"icon"} w={13} h={13} x={3.5} y={3.5}><svg width="13" height="13" fill="none" stroke="#5f6a63" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5416666666666666)"><path d="m9 18 6-6-6-6"></path></g></svg></Frame>
</Frame>
<Text name={"We’re trying issue 940"} x={42} y={6.1} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#55645a">{"We’re trying issue 940"}</Text>
<Text name={"2"} x={234} y={6.06} textAutoResize="width" font="Inter" size={11} weight={500} lineHeight={15.95} color="#8f5600">{"2"}</Text>
</Frame>
<Frame name={"pseudo::before"} x={21} y={64} w={1} h={386} bg="#dbe3d8">

</Frame>
<Frame name={"div.tree-row.repo"} x={8} y={452} w={247} h={30} rounded={5}>
<Frame name={"button.twist"} x={4} y={5} w={20} h={20} rounded={4}>
<Frame name={"icon"} w={13} h={13} x={3.5} y={3.5}><svg width="13" height="13" fill="none" stroke="#5f6a63" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5416666666666666)"><path d="m9 18 6-6-6-6"></path></g></svg></Frame>
</Frame>
<Frame name={"a"} x={28} y={2} w={196} h={26} flex="row" gap={7} pt={0} pr={0} pb={0} pl={0} justify="start" items="center">
<Frame name={"icon"} w={14} h={14}><svg width="14" height="14" fill="none" stroke="#5f6a63" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5833333333333334)"><path d="M9 20H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H20a2 2 0 0 1 2 2v5"></path><circle cx="13" cy="12" r="2"></circle><path d="M18 19c-2.8 0-5-2.2-5-5v8"></path><circle cx="20" cy="19" r="2"></circle></g></svg></Frame>
<Text name={"atlas-docs"} textAutoResize="width" font="JetBrains Mono" size={12} weight={500} lineHeight={17.4} color="#55645a">{"atlas-docs"}</Text>
</Frame>
<Text name={"1"} x={234} y={6.06} textAutoResize="width" font="Inter" size={11} weight={500} lineHeight={15.95} color="#8f5600">{"1"}</Text>
</Frame>
<Frame name={"div.tree-row.repo"} x={8} y={482} w={247} h={30} rounded={5}>
<Frame name={"button.twist"} x={4} y={5} w={20} h={20} rounded={4}>
<Frame name={"icon"} w={13} h={13} x={3.5} y={3.5}><svg width="13" height="13" fill="none" stroke="#5f6a63" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5416666666666666)"><path d="m9 18 6-6-6-6"></path></g></svg></Frame>
</Frame>
<Frame name={"a"} x={28} y={2} w={184} h={26} flex="row" gap={7} pt={0} pr={0} pb={0} pl={0} justify="start" items="center">
<Frame name={"icon"} w={14} h={14}><svg width="14" height="14" fill="none" stroke="#5f6a63" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5833333333333334)"><path d="M9 20H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H20a2 2 0 0 1 2 2v5"></path><circle cx="13" cy="12" r="2"></circle><path d="M18 19c-2.8 0-5-2.2-5-5v8"></path><circle cx="20" cy="19" r="2"></circle></g></svg></Frame>
<Text name={"billing-api"} textAutoResize="width" font="JetBrains Mono" size={12} weight={500} lineHeight={17.4} color="#55645a">{"billing-api"}</Text>
</Frame>
<Frame name={"span.dot.working"} x={216} y={11} w={8} h={8} bg="#1f7446" rounded={4} shadow="0 0 0 0 #1f74468c">

</Frame>
<Text name={"1"} x={234} y={6.06} textAutoResize="width" font="Inter" size={11} weight={500} lineHeight={15.95} color="#8f5600">{"1"}</Text>
</Frame>
</Frame>
<Frame name={"div.side-foot"} x={0} y={657} w={263} h={143} stroke="#dbe3d8" strokeAlign="inside" strokeWeights={{ top: 1, right: 0, bottom: 0, left: 0 }}>
<Frame name={"a.nav-item"} x={8} y={7} w={247} h={30} rounded={5} flex="row" gap={8} pt={2} pr={8} pb={2} pl={8} justify="start" items="center">
<Frame name={"icon"} w={15} h={15}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><path d="M11 21.73a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73z"></path><path d="M12 22V12"></path><path d="m3.3 7 7.703 4.734a2 2 0 0 0 1.994 0L20.7 7"></path><path d="m7.5 4.27 9 5.15"></path></g></svg></Frame>
<Frame name={"span.truncate"} w={56} h={18.84} overflow="hidden">
<Text name={"Add-ons"} x={0} y={-0.43} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Add-ons"}</Text>
</Frame>
</Frame>
<Frame name={"a.nav-item"} x={8} y={39} w={247} h={30} rounded={5} flex="row" gap={8} pt={2} pr={8} pb={2} pl={8} justify="start" items="center">
<Frame name={"icon"} w={15} h={15}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><path d="m12 14 4-4"></path><path d="M3.34 19a10 10 0 1 1 17.32 0"></path></g></svg></Frame>
<Frame name={"span.truncate"} w={40} h={18.84} overflow="hidden">
<Text name={"Usage"} x={0} y={-0.43} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Usage"}</Text>
</Frame>
</Frame>
<Frame name={"a.nav-item"} x={8} y={71} w={247} h={30} rounded={5} flex="row" gap={8} pt={2} pr={8} pb={2} pl={8} justify="start" items="center">
<Frame name={"icon"} w={15} h={15}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><rect width="8" height="8" x="3" y="3" rx="2"></rect><path d="M7 11v4a2 2 0 0 0 2 2h4"></path><rect width="8" height="8" x="13" y="13" rx="2"></rect></g></svg></Frame>
<Frame name={"span.truncate"} w={66} h={18.84} overflow="hidden">
<Text name={"Workflows"} x={0} y={-0.43} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Workflows"}</Text>
</Frame>
</Frame>
<Frame name={"div.row"} x={8} y={107} w={247} h={30} flex="row" gap={8} pt={0} pr={2} pb={0} pl={8} justify="start" items="center">
<Frame name={"icon"} w={15} h={15}><svg width="15" height="15" fill="none" stroke="#5f6a63" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><rect width="20" height="8" x="2" y="2" rx="2" ry="2"></rect><rect width="20" height="8" x="2" y="14" rx="2" ry="2"></rect><line x1="6" x2="6.01" y1="6" y2="6"></line><line x1="6" x2="6.01" y1="18" y2="18"></line></g></svg></Frame>
<Frame name={"span.mono.grow"} w={106} h={17.39} overflow="hidden">
<Text name={"Sample data"} x={0} y={-0.7} textAutoResize="width" font="JetBrains Mono" size={12} weight={400} lineHeight={17.4} color="#55645a">{"Sample data"}</Text>
</Frame>
<Frame name={"a.icon-btn"} w={28} h={28} bg="#f0f4ee" rounded={5}>
<Frame name={"icon"} w={15} h={15} x={6.5} y={6.5}><svg width="15" height="15" fill="none" stroke="#15231b" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z"></path><circle cx="12" cy="12" r="3"></circle></g></svg></Frame>
</Frame>
<Frame name={"button.icon-btn"} w={28} h={28} rounded={5}>
<Frame name={"icon"} w={15} h={15} x={6.5} y={6.5}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><line x1="21" x2="14" y1="4" y2="4"></line><line x1="10" x2="3" y1="4" y2="4"></line><line x1="21" x2="12" y1="12" y2="12"></line><line x1="8" x2="3" y1="12" y2="12"></line><line x1="21" x2="16" y1="20" y2="20"></line><line x1="12" x2="3" y1="20" y2="20"></line><line x1="14" x2="14" y1="2" y2="6"></line><line x1="8" x2="8" y1="10" y2="14"></line><line x1="16" x2="16" y1="18" y2="22"></line></g></svg></Frame>
</Frame>
<Frame name={"button.icon-btn"} w={28} h={28} rounded={5}>
<Frame name={"icon"} w={15} h={15} x={6.5} y={6.5}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4"></path><polyline points="16 17 21 12 16 7"></polyline><line x1="21" x2="9" y1="12" y2="12"></line></g></svg></Frame>
</Frame>
</Frame>
</Frame>
<Frame name={"span.strip-icon"} x={256} y={394} w={20} h={12} opacity={0}>
<Frame name={"icon"} w={12} h={12} x={4} y={0}><svg width="12" height="12" fill="none" stroke="#15231b" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5)"><path d="M3 19V5"></path><path d="m13 6-6 6 6 6"></path><path d="M7 12h14"></path></g></svg></Frame>
</Frame>
<Frame name={"pseudo::before"} x={256} y={0} w={20} h={800} bg="#e3e6e1" opacity={0}>

</Frame>
<Frame name={"pseudo::after"} x={NaN} y={NaN} w={4} h={28} bg="#55645a" rounded={2} opacity={0}>

</Frame>
</Frame>
<Frame name={"header.topbar"} x={264} y={0} w={1016} h={44} bg="#f7f9f5" flex="row" gap={8} pt={0} pr={12} pb={1} pl={16} justify="start" items="center">
<Frame name={"nav.crumbs"} w={890} h={24.84} flex="row" gap={2} pt={0} pr={0} pb={0} pl={0} justify="start" items="center">
<Frame name={"a"} w={62} h={24.84} rounded={4} overflow="hidden">
<Text name={"Settings"} x={6} y={2.57} textAutoResize="width" font="Inter" size={13} weight={400} lineHeight={18.85} color="#55645a">{"Settings"}</Text>
</Frame>
<Frame name={"icon"} w={12} h={12}><svg width="12" height="12" fill="none" stroke="#778673" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5)"><path d="m9 18 6-6-6-6"></path></g></svg></Frame>
<Frame name={"span.here"} w={60} h={24.84} rounded={4} overflow="hidden">
<Text name={"Service"} x={6} y={2.57} textAutoResize="width" font="Inter" size={13} weight={600} lineHeight={18.85} color="#55645a">{"Service"}</Text>
</Frame>
</Frame>
<Frame name={"button.icon-btn.bell"} w={28} h={28} rounded={5}>
<Frame name={"icon"} w={16} h={16} x={6} y={6}><svg width="16" height="16" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.6666666666666666)"><path d="M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9"></path><path d="M10.3 21a1.94 1.94 0 0 0 3.4 0"></path></g></svg></Frame>
<Frame name={"span.count.error"} x={15} y={-2} w={16} h={16} bg="#fbe9eb" rounded={8} shadow="0 0 0 2 #f7f9f5">
<Text name={"8"} x={4.5} y={-0.94} textAutoResize="width" font="Inter" size={11} weight={600} lineHeight={15.95} color="#b02f3d">{"8"}</Text>
</Frame>
</Frame>
<Frame name={"button.live"} w={54} h={28} rounded={5} flex="row" gap={6} pt={0} pr={8} pb={0} pl={8} justify="start" items="center">
<Frame name={"i.dot.working"} w={8} h={8} bg="#1f7446" rounded={4}>

</Frame>
<Text name={"Live"} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#55645a">{"Live"}</Text>
</Frame>
</Frame>
<Frame name={"div.view-body.svc-shell"} x={264} y={44} w={1016} h={756} overflow="hidden">
<Frame name={"nav.svc-nav"} x={0} y={0} w={208} h={541} overflow="hidden">
<Frame name={"a.nav-item"} x={8} y={16} w={191} h={30} rounded={5}>
<Frame name={"icon"} w={15} h={15} x={8} y={7.5}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><rect width="20" height="8" x="2" y="2" rx="2" ry="2"></rect><rect width="20" height="8" x="2" y="14" rx="2" ry="2"></rect><line x1="6" x2="6.01" y1="6" y2="6"></line><line x1="6" x2="6.01" y1="18" y2="18"></line></g></svg></Frame>
<Text name={"Machines"} x={31} y={5.15} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Machines"}</Text>
<Text name={"2 of 3 online"} x={116} y={6.06} textAutoResize="width" font="Inter" size={11} weight={500} lineHeight={15.95} color="#55645a">{"2 of 3 online"}</Text>
</Frame>
<Frame name={"a.nav-item"} x={8} y={47} w={191} h={30} rounded={5} flex="row" gap={8} pt={2} pr={8} pb={2} pl={8} justify="start" items="center">
<Frame name={"icon"} w={15} h={15}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><path d="M2.586 17.414A2 2 0 0 0 2 18.828V21a1 1 0 0 0 1 1h3a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h1a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h.172a2 2 0 0 0 1.414-.586l.814-.814a6.5 6.5 0 1 0-4-4z"></path><circle cx="16.5" cy="7.5" r=".5" fill="#55645a"></circle></g></svg></Frame>
<Text name={"Harnesses"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Harnesses"}</Text>
</Frame>
<Frame name={"a.nav-item"} x={8} y={78} w={191} h={30} rounded={5} flex="row" gap={8} pt={2} pr={8} pb={2} pl={8} justify="start" items="center">
<Frame name={"icon"} w={15} h={15}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><path d="M11 21.73a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73z"></path><path d="M12 22V12"></path><path d="m3.3 7 7.703 4.734a2 2 0 0 0 1.994 0L20.7 7"></path><path d="m7.5 4.27 9 5.15"></path></g></svg></Frame>
<Text name={"Add-ons"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Add-ons"}</Text>
</Frame>
<Frame name={"a.nav-item"} x={8} y={109} w={191} h={30} rounded={5} flex="row" gap={8} pt={2} pr={8} pb={2} pl={8} justify="start" items="center">
<Frame name={"icon"} w={15} h={15}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><rect width="14" height="20" x="5" y="2" rx="2" ry="2"></rect><path d="M12 18h.01"></path></g></svg></Frame>
<Text name={"Notifications"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Notifications"}</Text>
</Frame>
<Frame name={"a.nav-item"} x={8} y={140} w={191} h={30} rounded={5} flex="row" gap={8} pt={2} pr={8} pb={2} pl={8} justify="start" items="center">
<Frame name={"icon"} w={15} h={15}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><rect width="8" height="8" x="3" y="3" rx="2"></rect><path d="M7 11v4a2 2 0 0 0 2 2h4"></path><rect width="8" height="8" x="13" y="13" rx="2"></rect></g></svg></Frame>
<Text name={"Workflows"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Workflows"}</Text>
</Frame>
<Frame name={"span.svc-nav-sep"} x={16} y={177} w={175} h={1} bg="#dbe3d8">

</Frame>
<Frame name={"a.nav-item"} x={8} y={185} w={191} h={30} bg="#15231b17" rounded={5} flex="row" gap={8} pt={2} pr={8} pb={2} pl={8} justify="start" items="center">
<Frame name={"icon"} w={15} h={15}><svg width="15" height="15" fill="none" stroke="#15231b" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><circle cx="13.5" cy="6.5" r=".5" fill="#15231b"></circle><circle cx="17.5" cy="10.5" r=".5" fill="#15231b"></circle><circle cx="8.5" cy="7.5" r=".5" fill="#15231b"></circle><circle cx="6.5" cy="12.5" r=".5" fill="#15231b"></circle><path d="M12 2C6.5 2 2 6.5 2 12s4.5 10 10 10c.926 0 1.648-.746 1.648-1.688 0-.437-.18-.835-.437-1.125-.29-.289-.438-.652-.438-1.125a1.64 1.64 0 0 1 1.668-1.668h1.996c3.051 0 5.555-2.503 5.555-5.554C21.965 6.012 17.461 2 12 2z"></path></g></svg></Frame>
<Text name={"Appearance"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#15231b">{"Appearance"}</Text>
</Frame>
<Frame name={"a.nav-item"} x={8} y={216} w={191} h={30} rounded={5} flex="row" gap={8} pt={2} pr={8} pb={2} pl={8} justify="start" items="center">
<Frame name={"icon"} w={15} h={15}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><line x1="21" x2="14" y1="4" y2="4"></line><line x1="10" x2="3" y1="4" y2="4"></line><line x1="21" x2="12" y1="12" y2="12"></line><line x1="8" x2="3" y1="12" y2="12"></line><line x1="21" x2="16" y1="20" y2="20"></line><line x1="12" x2="3" y1="20" y2="20"></line><line x1="14" x2="14" y1="2" y2="6"></line><line x1="8" x2="8" y1="10" y2="14"></line><line x1="16" x2="16" y1="18" y2="22"></line></g></svg></Frame>
<Text name={"Defaults"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Defaults"}</Text>
</Frame>
<Frame name={"a.nav-item"} x={8} y={247} w={191} h={30} rounded={5} flex="row" gap={8} pt={2} pr={8} pb={2} pl={8} justify="start" items="center">
<Frame name={"icon"} w={15} h={15}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><path d="M12 20h.01"></path><path d="M2 8.82a15 15 0 0 1 20 0"></path><path d="M5 12.859a10 10 0 0 1 14 0"></path><path d="M8.5 16.429a5 5 0 0 1 7 0"></path></g></svg></Frame>
<Text name={"Remote access"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Remote access"}</Text>
</Frame>
<Frame name={"a.nav-item"} x={8} y={278} w={191} h={30} rounded={5} flex="row" gap={8} pt={2} pr={8} pb={2} pl={8} justify="start" items="center">
<Frame name={"icon"} w={15} h={15}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><line x1="10" x2="14" y1="2" y2="2"></line><line x1="12" x2="15" y1="14" y2="11"></line><circle cx="12" cy="14" r="8"></circle></g></svg></Frame>
<Text name={"Stall watch"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Stall watch"}</Text>
</Frame>
<Frame name={"a.nav-item"} x={8} y={309} w={191} h={30} rounded={5} flex="row" gap={8} pt={2} pr={8} pb={2} pl={8} justify="start" items="center">
<Frame name={"icon"} w={15} h={15}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><rect width="8" height="8" x="3" y="3" rx="2"></rect><path d="M7 11v4a2 2 0 0 0 2 2h4"></path><rect width="8" height="8" x="13" y="13" rx="2"></rect></g></svg></Frame>
<Text name={"Workflow"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Workflow"}</Text>
</Frame>
<Frame name={"a.nav-item"} x={8} y={340} w={191} h={30} rounded={5} flex="row" gap={8} pt={2} pr={8} pb={2} pl={8} justify="start" items="center">
<Frame name={"icon"} w={15} h={15}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><line x1="21" x2="14" y1="4" y2="4"></line><line x1="10" x2="3" y1="4" y2="4"></line><line x1="21" x2="12" y1="12" y2="12"></line><line x1="8" x2="3" y1="12" y2="12"></line><line x1="21" x2="16" y1="20" y2="20"></line><line x1="12" x2="3" y1="20" y2="20"></line><line x1="14" x2="14" y1="2" y2="6"></line><line x1="8" x2="8" y1="10" y2="14"></line><line x1="16" x2="16" y1="18" y2="22"></line></g></svg></Frame>
<Text name={"Models"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Models"}</Text>
</Frame>
<Frame name={"a.nav-item"} x={8} y={371} w={191} h={30} rounded={5} flex="row" gap={8} pt={2} pr={8} pb={2} pl={8} justify="start" items="center">
<Frame name={"icon"} w={15} h={15}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><circle cx="12" cy="12" r="3"></circle><line x1="3" x2="9" y1="12" y2="12"></line><line x1="15" x2="21" y1="12" y2="12"></line></g></svg></Frame>
<Text name={"Git messages"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Git messages"}</Text>
</Frame>
<Frame name={"a.nav-item"} x={8} y={402} w={191} h={30} rounded={5} flex="row" gap={8} pt={2} pr={8} pb={2} pl={8} justify="start" items="center">
<Frame name={"icon"} w={15} h={15}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><path d="M12 22v-5"></path><path d="M9 8V2"></path><path d="M15 8V2"></path><path d="M18 8v5a4 4 0 0 1-4 4h-4a4 4 0 0 1-4-4V8Z"></path></g></svg></Frame>
<Text name={"Connections"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Connections"}</Text>
</Frame>
<Frame name={"a.nav-item"} x={8} y={433} w={191} h={30} rounded={5} flex="row" gap={8} pt={2} pr={8} pb={2} pl={8} justify="start" items="center">
<Frame name={"icon"} w={15} h={15}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"></path><path d="M14 2v4a2 2 0 0 0 2 2h4"></path><path d="M10 9H8"></path><path d="M16 13H8"></path><path d="M16 17H8"></path></g></svg></Frame>
<Text name={"Session reports"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Session reports"}</Text>
</Frame>
<Frame name={"a.nav-item"} x={8} y={464} w={191} h={30} rounded={5} flex="row" gap={8} pt={2} pr={8} pb={2} pl={8} justify="start" items="center">
<Frame name={"icon"} w={15} h={15}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><rect width="20" height="5" x="2" y="3" rx="1"></rect><path d="M4 8v11a2 2 0 0 0 2 2h2"></path><path d="M20 8v11a2 2 0 0 1-2 2h-2"></path><path d="m9 15 3-3 3 3"></path><path d="M12 12v9"></path></g></svg></Frame>
<Text name={"Portable backup"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"Portable backup"}</Text>
</Frame>
<Frame name={"a.nav-item"} x={8} y={495} w={191} h={30} rounded={5} flex="row" gap={8} pt={2} pr={8} pb={2} pl={8} justify="start" items="center">
<Frame name={"icon"} w={15} h={15}><svg width="15" height="15" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.625)"><circle cx="12" cy="12" r="10"></circle><path d="M12 16v-4"></path><path d="M12 8h.01"></path></g></svg></Frame>
<Text name={"About"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#55645a">{"About"}</Text>
</Frame>
</Frame>
<Frame name={"div.page-head"} x={240} y={16} w={744} h={30.75}>
<Text name={"Appearance"} x={0} y={-0.37} textAutoResize="width" font="Inter" size={15} weight={600} lineHeight={21.75} color="#15231b" letterSpacing={-0.15}>{"Appearance"}</Text>
<Text name={"Theme, density and sideb…"} x={99.52} y={1.03} textAutoResize="width" font="Inter" size={13} weight={400} lineHeight={18.85} color="#55645a">{"Theme, density and sidebar."}</Text>
<Frame name={"span.svc-saved"} x={283.52} y={10.88} w={52} h={0} opacity={0}>

</Frame>
</Frame>
<Text name={"Theme"} x={240} y={63.33} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#15231b">{"Theme"}</Text>
<Text name={"Field is the light palet…"} x={240} y={84.39} textAutoResize="width" font="Inter" size={12} weight={400} lineHeight={17.4} color="#55645a">{"Field is the light palette. Dusk is the dark palette."}</Text>
<Frame name={"div.seg"} x={544} y={68.86} w={261} h={28} bg="#e8ede5" rounded={5}>
<Frame name={"button"} x={2} y={2} w={66} h={24} rounded={3} flex="row" gap={6} pt={0} pr={10} pb={0} pl={10} justify="start" items="center">
<Frame name={"icon"} w={13} h={13}><svg width="13" height="13" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5416666666666666)"><circle cx="12" cy="12" r="4"></circle><path d="M12 2v2"></path><path d="M12 20v2"></path><path d="m4.93 4.93 1.41 1.41"></path><path d="m17.66 17.66 1.41 1.41"></path><path d="M2 12h2"></path><path d="M20 12h2"></path><path d="m6.34 17.66-1.41 1.41"></path><path d="m19.07 4.93-1.41 1.41"></path></g></svg></Frame>
<Text name={"Field"} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#55645a">{"Field"}</Text>
</Frame>
<Frame name={"button"} x={70} y={2} w={68} h={24} rounded={3} flex="row" gap={6} pt={0} pr={10} pb={0} pl={10} justify="start" items="center">
<Frame name={"icon"} w={13} h={13}><svg width="13" height="13" fill="none" stroke="#55645a" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5416666666666666)"><path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"></path></g></svg></Frame>
<Text name={"Dusk"} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#55645a">{"Dusk"}</Text>
</Frame>
<Frame name={"button"} x={140} y={2} w={119} h={24} bg="#ffffff" rounded={3} shadow="0 1 2 0 #16301c0f, 0 2 8 0 #16301c0f" flex="row" gap={6} pt={0} pr={10} pb={0} pl={10} justify="start" items="center">
<Frame name={"icon"} w={13} h={13}><svg width="13" height="13" fill="none" stroke="#15231b" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><g transform="translate(0 0) scale(0.5416666666666666)"><rect width="20" height="14" x="2" y="3" rx="2"></rect><line x1="8" x2="16" y1="21" y2="21"></line><line x1="12" x2="12" y1="17" y2="21"></line></g></svg></Frame>
<Text name={"Match system"} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#15231b">{"Match system"}</Text>
</Frame>
</Frame>
<Text name={"Density"} x={240} y={120.56} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#15231b">{"Density"}</Text>
<Text name={"Compact fits more rows. …"} x={240} y={141.63} textAutoResize="width" font="Inter" size={12} weight={400} lineHeight={17.4} color="#55645a">{"Compact fits more rows. Regular gives each row\nmore room."}</Text>
<Frame name={"div.seg"} x={544} y={134.8} w={142} h={28} bg="#e8ede5" rounded={5}>
<Frame name={"button"} x={2} y={2} w={72} h={24} bg="#ffffff" rounded={3} shadow="0 1 2 0 #16301c0f, 0 2 8 0 #16301c0f" flex="row" gap={6} pt={0} pr={10} pb={0} pl={10} justify="start" items="center">
<Text name={"Compact"} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#15231b">{"Compact"}</Text>
</Frame>
<Frame name={"button"} x={76} y={2} w={64} h={24} rounded={3} flex="row" gap={6} pt={0} pr={10} pb={0} pl={10} justify="start" items="center">
<Text name={"Regular"} textAutoResize="width" font="Inter" size={12} weight={500} lineHeight={17.4} color="#55645a">{"Regular"}</Text>
</Frame>
</Frame>
<Text name={"Sidebar"} x={240} y={195.18} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#15231b">{"Sidebar"}</Text>
<Text name={"Fold it to a rail of ico…"} x={240} y={216.25} textAutoResize="width" font="Inter" size={12} weight={400} lineHeight={17.4} color="#55645a">{"Fold it to a rail of icons."}</Text>
<Frame name={"button.switch"} x={544} y={203.3} w={30} h={18} bg="#778673" rounded={9}>
<Frame name={"pseudo::after"} x={2} y={2} w={14} h={14} bg="#ffffff" rounded={7} shadow="0 1 2 0 #16301c0f, 0 2 8 0 #16301c0f">

</Frame>
</Frame>
<Text name={"FONTS"} x={240} y={258.87} textAutoResize="width" font="Inter" size={11} weight={600} lineHeight={15.95} color="#5f6a63" letterSpacing={0.44}>{"FONTS"}</Text>
<Text name={"Interface"} x={240} y={293.93} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#15231b">{"Interface"}</Text>
<Frame name={"appearance-interface-font uic2"} x={544} y={289.78} w={230} h={28} bg="#ffffff" stroke="#778673" strokeAlign="inside" strokeWidth={1} rounded={5} overflow="hidden">
<Text name={"Inter, comes with Studio"} x={11} y={4.58} textAutoResize="width" font="Inter" size={13} weight={400} lineHeight={18.85} color="#15231b">{"Inter, comes with Studio"}</Text>
</Frame>
<Text name={"Terminal and code"} x={240} y={341.36} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#15231b">{"Terminal and code"}</Text>
<Instance of="TextField" name={"TextField"} Size="Default" State="Enabled" Value={"JetBrains Mono"} x={544} y={336.78} w={230} h={28} />
<Text name={"Any font on this compute…"} x={544} y={368.58} textAutoResize="width" font="Inter" size={12} weight={400} lineHeight={17.4} color="#55645a">{"Any font on this computer works by name."}</Text>
<Text name={"Terminal size"} x={240} y={409.33} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#15231b">{"Terminal size"}</Text>
<Frame name={"span.row"} x={544} y={405.17} w={440} h={28}>
<Instance of="TextField" name={"TextField"} Size="Default" State="Enabled" Value={"13"} x={0} y={0} w={96} h={28} />
<Text name={"px"} x={104} y={4.15} textAutoResize="width" font="Inter" size={13} weight={400} lineHeight={18.85} color="#55645a">{"px"}</Text>
</Frame>
<Text name={"Ligatures"} x={240} y={453.75} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#15231b">{"Ligatures"}</Text>
<Frame name={"button.switch"} x={544} y={452.17} w={30} h={18} bg="#778673" rounded={9}>
<Frame name={"pseudo::after"} x={2} y={2} w={14} h={14} bg="#ffffff" rounded={7} shadow="0 1 2 0 #16301c0f, 0 2 8 0 #16301c0f">

</Frame>
</Frame>
<Text name={"Terminal preview"} x={240} y={498.59} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#15231b">{"Terminal preview"}</Text>
<Frame name={"pre.svc-font-preview"} x={544} y={494.02} w={440} h={95.38} bg="#17131a" rounded={8}>
<Text name={"❯ git status\nOn branch d…"} x={10} y={9.07} textAutoResize="width" font="JetBrains Mono" size={13} weight={400} lineHeight={18.85} color="#ebe2e8">{"❯ git status\nOn branch dev, nothing to commit\n❯ pnpm test -- --run  => !== <=\n✓ Tests passed  0O 1lI  {} [] ()"}</Text>
</Frame>
<Text name={"Preview"} x={240} y={611.97} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#15231b">{"Preview"}</Text>
<Frame name={"div.svc-preview"} x={544} y={607.39} w={440} h={140} bg="#ffffff" stroke="#dbe3d8" strokeAlign="inside" strokeWidth={1} rounded={8}>
<Frame name={"div.list-row"} x={5} y={5} w={430} h={30} bg="#dcebdc" rounded={5} flex="row" gap={8} pt={0} pr={10} pb={0} pl={10} justify="start" items="center">
<Frame name={"i.dot.waiting"} w={8} h={8} bg="#8f5600" rounded={4}>

</Frame>
<Text name={"Build lead"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#15231b">{"Build lead"}</Text>
<Frame name={"span.muted.grow"} w={278} h={18.84} overflow="hidden">
<Text name={"Waiting for your answer"} x={0} y={-0.43} textAutoResize="width" font="Inter" size={13} weight={400} lineHeight={18.85} color="#55645a">{"Waiting for your answer"}</Text>
</Frame>
<Text name={"18 min"} textAutoResize="width" font="Inter" size={12} weight={400} lineHeight={17.4} color="#8f5600">{"18 min"}</Text>
</Frame>
<Frame name={"div.list-row"} x={5} y={35} w={430} h={30} rounded={5} flex="row" gap={8} pt={0} pr={10} pb={0} pl={10} justify="start" items="center">
<Frame name={"i.dot.working"} w={8} h={8} bg="#1f7446" rounded={4}>

</Frame>
<Text name={"Builder 1"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#15231b">{"Builder 1"}</Text>
<Frame name={"span.muted.grow"} w={250} h={18.84} overflow="hidden">
<Text name={"Editing Sidebar.tsx"} x={0} y={-0.43} textAutoResize="width" font="Inter" size={13} weight={400} lineHeight={18.85} color="#55645a">{"Editing Sidebar.tsx"}</Text>
</Frame>
<Frame name={"span.tag"} w={73} h={17.94} bg="#f0f4ee" rounded={4}>
<Text name={"LS-A01-14"} x={5} y={0.03} textAutoResize="width" font="JetBrains Mono" size={11} weight={400} lineHeight={15.95} color="#55645a">{"LS-A01-14"}</Text>
</Frame>
</Frame>
<Frame name={"div.list-row"} x={5} y={65} w={430} h={30} rounded={5} flex="row" gap={8} pt={0} pr={10} pb={0} pl={10} justify="start" items="center">
<Frame name={"i.dot.idle"} w={8} h={8} stroke="#5f6a63" strokeAlign="inside" strokeWidth={1} rounded={4}>

</Frame>
<Text name={"Test runner"} textAutoResize="width" font="Inter" size={13} weight={500} lineHeight={18.85} color="#15231b">{"Test runner"}</Text>
<Frame name={"span.muted.grow"} w={315} h={18.84} overflow="hidden">
<Text name={"Idle"} x={0} y={-0.43} textAutoResize="width" font="Inter" size={13} weight={400} lineHeight={18.85} color="#55645a">{"Idle"}</Text>
</Frame>
</Frame>
<Frame name={"div.row"} x={5} y={95} w={430} h={40}>
<Instance of="Button" name={"Button"} Kind="Primary" Size="Default" State="Enabled" Label={"Allow"} x={10} y={8} w={56} h={28} />
<Instance of="Button" name={"Button"} Kind="Default" Size="Default" State="Enabled" Label={"Deny"} x={74} y={8} w={54} h={28} />
<Instance of="TextField" name={"TextField"} Size="Default" State="Enabled" Value={"Or type another answer"} x={136} y={8} w={284} h={28} />
</Frame>
</Frame>
</Frame>
</Frame>
</Frame>
