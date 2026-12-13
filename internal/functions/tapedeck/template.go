package tapedeck

import (
	"fmt"
	"strings"
)

// Theme defines the visual palette for a SonicOS Signature Cassette Deck card.
type Theme struct {
	ID        string
	Label     string
	Primary   string
	Secondary string
	Accent    string
	LabelBG   string
}

var themes = map[string]Theme{
	"obsidian": {
		ID:        "obsidian",
		Label:     "Obsidian",
		Primary:   "#38BDF8",
		Secondary: "#F59E0B",
		Accent:    "#22D3EE",
		LabelBG:   "#EFE8C8",
	},
	"steel": {
		ID:        "steel",
		Label:     "Steel",
		Primary:   "#5C8CA8",
		Secondary: "#EF4444",
		Accent:    "#93C5FD",
		LabelBG:   "#F2ECC2",
	},
	"crimson": {
		ID:        "crimson",
		Label:     "Crimson",
		Primary:   "#FB7185",
		Secondary: "#38BDF8",
		Accent:    "#F43F5E",
		LabelBG:   "#F5E9DC",
	},
	"lime": {
		ID:        "lime",
		Label:     "Lime",
		Primary:   "#A3E635",
		Secondary: "#F43F5E",
		Accent:    "#BEF264",
		LabelBG:   "#EDF5D3",
	},
	"amber": {
		ID:        "amber",
		Label:     "Amber",
		Primary:   "#F59E0B",
		Secondary: "#38BDF8",
		Accent:    "#FBBF24",
		LabelBG:   "#F5ECD2",
	},
}

// DefaultTheme returns the default SonicOS Tape Deck theme.
func DefaultTheme() Theme {
	return themes["obsidian"]
}

// ResolveTheme looks up a theme preset by name, falling back cleanly to obsidian.
func ResolveTheme(name string) (Theme, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		return DefaultTheme(), false
	}
	switch key {
	case "cobalt", "cyan", "blue", "dark", "default":
		key = "obsidian"
	case "red", "rose":
		key = "crimson"
	case "green", "acid", "neon":
		key = "lime"
	case "gold", "violet":
		key = "amber"
	}
	t, ok := themes[key]
	if !ok {
		return DefaultTheme(), false
	}
	return t, true
}

// ThemeNames returns the canonical theme identifiers in display order.
func ThemeNames() []string {
	return []string{"obsidian", "steel", "crimson", "lime", "amber"}
}

// CardConfig configures rendering of a SonicOS Cassette Deck HTML card.
type CardConfig struct {
	Title           string
	Artist          string
	AudioBase64     string
	AudioMIME       string
	MetaLabel       string
	CoverDataURI    string
	Theme           Theme
	IncludeDrumPads bool
}

// EscapeJSString escapes raw text for safe embedding inside a double-quoted JS string literal.
func EscapeJSString(raw string) string {
	var sb strings.Builder
	sb.Grow(len(raw) + 8)
	for _, ch := range raw {
		switch ch {
		case '\\':
			sb.WriteString(`\\`)
		case '"':
			sb.WriteString(`\"`)
		case '\n':
			sb.WriteString(`\n`)
		case '\r':
			sb.WriteString(`\r`)
		case '\t':
			sb.WriteString(`\t`)
		case '\u2028':
			sb.WriteString(`\u2028`)
		case '\u2029':
			sb.WriteString(`\u2029`)
		default:
			sb.WriteRune(ch)
		}
	}
	return strings.ReplaceAll(sb.String(), "</", `<\/`)
}

// EstimateOverheadBytes measures the exact UTF-8 byte length of the rendered HTML
// template without embedded base64 audio bytes.
func EstimateOverheadBytes(cfg CardConfig) int {
	cfg.AudioBase64 = ""
	return len(RenderHTML(cfg))
}

// RenderHTML builds a self-contained single-file HTML/CSS/WebAudio SonicOS Tape Deck.
func RenderHTML(cfg CardConfig) string {
	theme := cfg.Theme
	if theme.Primary == "" {
		theme = DefaultTheme()
	}
	title := strings.TrimSpace(cfg.Title)
	if title == "" {
		title = "UNTITLED"
	}
	mime := strings.TrimSpace(cfg.AudioMIME)
	if mime == "" {
		mime = "audio/mpeg"
	}
	meta := strings.TrimSpace(cfg.MetaLabel)
	if meta == "" {
		meta = "HI-RES · SONICOS"
	}

	titleJS := EscapeJSString(title)
	artistJS := EscapeJSString(strings.TrimSpace(cfg.Artist))
	b64JS := EscapeJSString(cfg.AudioBase64)
	mimeJS := EscapeJSString(mime)
	metaJS := EscapeJSString(meta)
	coverJS := EscapeJSString(strings.TrimSpace(cfg.CoverDataURI))

	f4Class := "f4"
	padsToggleBtn := ""
	padsDrawerHTML := ""
	padJS := ""
	if cfg.IncludeDrumPads {
		padsToggleBtn = `<button id="pb" class="fn"><i></i><svg viewBox="0 0 14 11" fill="currentColor"><path d="M2 1.5h4v3.2H2zm6 0h4v3.2H8zm-6 4.8h4v3.2H2zm6 0h4v3.2H8z"/></svg><span>PADS</span></button>`
		padsDrawerHTML = `<div id="pads" class="pds"><button class="pad" data-pad="kick">KICK</button><button class="pad" data-pad="snare">SNARE</button><button class="pad" data-pad="hat">HAT</button><button class="pad" data-pad="sub">SUB</button></div>`
		padJS = `let pb=G("pb"),pads=G("pads");pb.onclick=()=>cls(pb,"r",pads.classList.toggle("open"));let tg=k=>{let c=C();if(!c)return;let t=c.currentTime+.01,x=(p,a,b,d)=>{sv(p,a,t);p.exponentialRampToValueAtTime(b,t+d);},tn=(tp,a,b,d,v)=>{let o=c.createOscillator(),g=c.createGain();o.type=tp;b>0?x(o.frequency,a,b,d):sv(o.frequency,a,t);x(g.gain,v,.001,d);o.connect(g);g.connect(c.destination);o.start(t);o.stop(t+d+.02);};if(k==="kick")tn("sine",148,42,.18,.56);else if(k==="sub"){[196,246.9,293.7].forEach(r=>tn("sawtooth",r,0,.34,.08));tn("sine",78,38,.34,.44);}else{let h=k==="hat",d=h?.05:.13,ns=c.createBufferSource(),f=c.createBiquadFilter(),g=c.createGain();ns.buffer=nb(c,1,d,h?3:2);f.type="highpass";f.frequency.value=h?7400:1150;x(g.gain,h?.24:.32,.001,d);ns.connect(f);f.connect(g);g.connect(c.destination);ns.start(t);if(!h)tn("triangle",185,108,.08,.24);}vu=mx(vu,.82);uv(vu);pk1();};D.querySelectorAll(".pad").forEach(p=>p.onclick=()=>{cls(p,"hld",1);setTimeout(()=>cls(p,"hld",0),90);tg(p.dataset.pad);});`
	} else {
		f4Class = "f4 np"
	}

	return fmt.Sprintf(`<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1,user-scalable=no,viewport-fit=cover"><title>SonicOS Deck</title><style>:root{--p:%s;--s:%s;--a:%s;--l:%s}*{margin:0;padding:0;box-sizing:border-box;-webkit-tap-highlight-color:transparent;-webkit-touch-callout:none;user-select:none}html,body{background:transparent;color:#e6ebf2;font:700 11px ui-monospace,Menlo,Consolas,monospace;font-variant-numeric:tabular-nums;overflow-x:hidden}.wr{padding:4px 2px;background:transparent}.wm{max-width:340px;margin:0 auto;display:flex;flex-direction:column;gap:9px;text-transform:uppercase;background:transparent;border:0;box-shadow:none;padding:0}.hd{display:flex;justify-content:space-between;align-items:center;padding:0 2px;font-size:7.5px;letter-spacing:1.1px;color:#94a3b8}.hd b{color:var(--p);font-weight:800}.ctl>div,.lcd,.fn{display:flex;flex-direction:column}.l1,.l3{display:flex;justify-content:space-between;align-items:center}.bay{border-radius:10px;background:#080b10;border:1px solid rgba(255,255,255,.1);box-shadow:inset 0 2px 8px rgba(0,0,0,.8);overflow:hidden}#viz{display:block;width:100%%;height:194px;touch-action:none;cursor:pointer}.trk{position:relative;height:6px;display:flex;align-items:center;background:#090d14;border:1px solid rgba(255,255,255,.1);border-radius:3px;box-shadow:inset 0 1px 2px rgba(0,0,0,.75)}.pg{position:absolute;left:0;top:0;bottom:0;width:0;background:linear-gradient(90deg,var(--p),var(--a));border-radius:3px;pointer-events:none}#sc{-webkit-appearance:none;appearance:none;position:relative;z-index:2;width:100%%;height:20px;background:transparent;outline:0;cursor:pointer}#sc::-webkit-slider-thumb{-webkit-appearance:none;width:13px;height:17px;border-radius:3px;background:linear-gradient(#f1f5f9 0%%,#cbd5e1 46%%,#475569 50%%,#cbd5e1 54%%,#94a3b8 100%%);border:1px solid #090c12;box-shadow:0 2px 5px rgba(0,0,0,.55),inset 0 1px 0 #fff}#sc::-moz-range-thumb{width:13px;height:17px;border-radius:3px;background:linear-gradient(#f1f5f9 0%%,#cbd5e1 46%%,#475569 50%%,#cbd5e1 54%%,#94a3b8 100%%);border:1px solid #090c12;box-shadow:0 2px 5px rgba(0,0,0,.55),inset 0 1px 0 #fff}.ctl,.bot,.f4,.lv,.pds{display:grid}.ctl{grid-template-columns:1fr 1fr 1.24fr;gap:7px}.ctl>div{gap:4px;align-items:center}.ctl span{font-size:7px;letter-spacing:.9px;color:rgba(226,232,240,.62);text-align:center}button{font:inherit;color:#f8fafc;border:1px solid #090c12;border-radius:6px;cursor:pointer;touch-action:none;display:flex;align-items:center;justify-content:center;transition:transform .04s}.kb{width:100%%;height:42px;background:linear-gradient(#2d3748,#1e2532);box-shadow:0 3px 0 #090c12,0 5px 10px rgba(0,0,0,.28),inset 0 1px 0 rgba(255,255,255,.16)}.kb:active,.kb.hld{transform:translateY(2px);box-shadow:0 1px 0 #090c12}.kb.pl{background:linear-gradient(var(--p),#1e4e6e);color:#fff;box-shadow:0 3px 0 #090c12,0 5px 12px rgba(0,0,0,.34),inset 0 1px 0 rgba(255,255,255,.32)}.kb.pl.on{background:linear-gradient(var(--s),#8f2424)}.bot{grid-template-columns:1.44fr 1fr;gap:8px;align-items:stretch}.lw{background:#090c12;padding:3px;border-radius:7px;border:1px solid rgba(255,255,255,.09);box-shadow:inset 0 2px 6px rgba(0,0,0,.55);display:flex}.lcd{flex:1;background:linear-gradient(#99ac8a,#889979);color:#141e11;border-radius:4px;padding:7px 8px;box-shadow:inset 0 2px 5px rgba(0,0,0,.42),inset 0 -1px 0 rgba(255,255,255,.22);justify-content:space-between;gap:5px;cursor:pointer}.l1,.l3{font-weight:800;line-height:1}.l1{font-size:12px}.l1 span:nth-child(2){font-size:10px;opacity:.85}.lv{grid-template-columns:repeat(16,1fr);gap:2px;height:10px}.lv i{display:block;background:#141e1124;border-radius:1px}.lv i.on{background:#141e11}.l3{font-size:8.5px}.f4{grid-template-columns:1fr 1fr;gap:5px}.f4.np #lp{grid-column:span 2}.fn,.pad{background:linear-gradient(#262d3b,#171c25);box-shadow:0 2px 0 #090c12,0 4px 8px rgba(0,0,0,.25),inset 0 1px 0 rgba(255,255,255,.11)}.fn{position:relative;min-height:34px;gap:1px;padding:4px 2px 3px}.fn svg{width:14px;height:11px;display:block}.ctl svg{width:18px;height:12px}#pl svg{width:16px;height:14px}.fn:active,.pad:active,.pad.hld{transform:translateY(1px);box-shadow:0 1px 0 #090c12}.fn span{font-size:6.5px;font-weight:800;letter-spacing:.7px;color:#9aa3b4}.fn i{position:absolute;top:4px;right:4px;width:4px;height:4px;border-radius:50%%;background:#2d3442}.fn.c i{background:var(--p);box-shadow:0 0 4px var(--p)}.fn.a i{background:var(--s);box-shadow:0 0 4px var(--s)}.fn.r i{background:#e04646;box-shadow:0 0 4px #e04646}.pds{display:none;grid-template-columns:repeat(4,1fr);gap:6px}.pds.open{display:grid}.pad{height:34px;font-size:8.5px;font-weight:800;letter-spacing:.8px;color:#cbd5e1}.pad:active,.pad.hld{border-color:var(--p);color:#fff}</style></head><body><div class="wr"><div class="wm"><div class="bay"><canvas id="viz"></canvas></div><div class="trk"><div id="pg" class="pg"></div><input id="sc" type="range" min="0" max="1000" value="0" aria-label="Seek"></div><div class="ctl"><div><span>-5S</span><button id="bk" class="kb" aria-label="Rew"><svg viewBox="0 0 18 12" fill="currentColor"><path d="M9 1v10L1 6zm8 0v10L9 6z"/></svg></button></div><div><span>+5S</span><button id="fw" class="kb" aria-label="Fwd"><svg viewBox="0 0 18 12" fill="currentColor"><path d="M1 1l8 5-8 5zm8 0l8 5-8 5z"/></svg></button></div><div><span>PLAY / PAUSE</span><button id="pl" class="kb pl" aria-label="Play"><svg id="plic" viewBox="0 0 16 14" fill="currentColor"><path d="M3 1l10 6-10 6z"/></svg></button></div></div><div class="bot"><div class="lw"><div id="lcd" class="lcd"><div class="l1"><span id="tc">00:00</span><span id="ls">||</span><span id="td">00:00</span></div><div id="lv" class="lv"></div><div class="l3"><span id="lfx">FX:CLEAN</span><span id="lrt">1.00X</span></div></div></div><div class="%s"><button id="vb" class="fn"><i></i><svg viewBox="0 0 14 11" fill="none" stroke="currentColor" stroke-width="1.3"><rect x="1" y="1" width="12" height="9" rx="1"/><circle cx="4.5" cy="5.5" r="1.4"/><circle cx="9.5" cy="5.5" r="1.4"/><path d="M5.5 8h3"/></svg><span>VIZ</span></button><button id="fxb" class="fn"><i></i><svg viewBox="0 0 14 11" fill="currentColor"><path d="M1 7h2v3H1zm3-4h2v7H4zm3 2h2v5H7zm3-4h2v9h-2z"/></svg><span>FX</span></button><button id="lp" class="fn"><i></i><svg viewBox="0 0 14 11" fill="none" stroke="currentColor" stroke-width="1.3"><path d="M3 3h7L8.5 1.5M11 8H4l1.5 1.5M3 3a2 2 0 00-2 2v1m10 2a2 2 0 002-2V5"/></svg><span>LOOP</span></button>%s</div></div>%s</div></div><script>
const CFG={title:"%s",artist:"%s",b64:"%s",mime:"%s",meta:"%s",cover:"%s",pri:"%s",sec:"%s",acc:"%s",lbl:"%s"};
(()=>{let M=Math,mn=M.min,mx=M.max,mf=M.floor,mr=M.round,D=document,G=i=>D.getElementById(i),T=(i,v)=>G(i).textContent=v,on=(e,t,f)=>e.addEventListener(t,f),cl=(v,a,b)=>mx(a,mn(b,v)),cls=(e,c,b)=>e.classList.toggle(c,!!b),vz=G("viz"),V=vz.getContext("2d"),sc=G("sc"),pg=G("pg"),pl=G("pl"),pi=G("plic"),vb=G("vb"),fb=G("fxb"),lp=G("lp"),lv=G("lv"),vus=[],B0="#080b10",L0="#cbd5e1",L1="#f1f5f9",FM="px ui-monospace,monospace",F1="800 11.5",F2="700 8",F3="800 9";for(let i=0;i<16;i++)vus.push(lv.appendChild(D.createElement("i")));let VM=["vinyl","bars","wave"],VN={vinyl:"TAPE",bars:"SPEC",wave:"WAVE"},FX={clean:["CLEAN",1,0,0,0,1,0],warm:["WARM",1,3.2,1.4,-1.2,1,.07],bass:["BASS+",1,9.5,-1,1.5,.94,0],slow:["SLOW",.84,2.2,0,-1.8,.78,.42],night:["NGHT",1.18,-.5,1.2,3.8,1,0],"8d":["8D",1,1.5,.5,1.5,.76,.3]},FXS=Object.keys(FX),by=0,cx=0,bf=0,sr=0,an=0,bF=0,mF=0,hF=0,xF=0,dG=0,wG=0,pn=0,fd=0,wd=0,pwd=0,ply=0,lpO=0,sk=0,of=0,rm=0,fi=0,fx="clean",fxR=1,sR=1,ang=0,ld=0,raf=0,tk=0,vi=0,vm="vinyl",vW=308,vH=194,dp=1,vu=0,pk=new Float32Array(24),cI=0,cO=0,pd=0,pm=0,lx=0,ly=0,xyT="";if(CFG.cover){cI=new Image();cI.onload=()=>{cO=1;d0();};cI.src=CFG.cover;}let z=n=>(n<10?"0":"")+n,fm=v=>{if(!(v>=0&&v<1e9))return"00:00";let s=mf(v);return z(mf(s/60))+":"+z(s%%60);},ss=(st,gl,m)=>{ply=st===1?1:0;cls(pl,"on",ply);pi.innerHTML=ply?'<path d="M3 1h3.5v12H3zm6.5 0H13v12H9.5z"/>':'<path d="M3 1l10 6-10 6z"/>';T("ls",gl);if(m)T("lfx",m);},b8=s=>{let r=atob(s),n=r.length,a=new Uint8Array(n);for(let i=0;i<n;i++)a[i]=r.charCodeAt(i);return a;},dd=(c,a)=>new Promise((ok,no)=>{try{let p=c.decodeAudioData(a,ok,no);p&&p.then&&p.then(ok,no);}catch(e){no(e);}}),du=()=>bf?bf.duration||0:0,cR=()=>cl(fxR*sR,.35,1.8),uh=()=>{T("lfx",xyT||("FX:"+FX[fx][0]));T("lrt",lpO?"LP "+cR().toFixed(1)+"X":cR().toFixed(2)+"X");cls(vb,"c",vm!=="vinyl");cls(fb,"a",fx!=="clean");cls(lp,"a",lpO);},uu=p=>{let d=du();T("tc",fm(p));T("td",fm(d));pg.style.width=(d>0?cl(p/d*100,0,100):0)+"%%";if(!sk)sc.value=d>0?String(mr(p/d*1e3)):"0";},uv=v=>{let n=cl(mr(v*16),0,16);vus.forEach((u,i)=>cls(u,"on",i<n));},pk1=()=>{if(!raf&&(ply||vu>.01)){ld=performance.now();raf=requestAnimationFrame(tk0);}},sy=()=>{if(!ply||!cx||!bf)return of;let n=cx.currentTime,dt=mx(0,n-rm);rm=n;let d=du()||1;of+=dt*cR();if(lpO)of%%=d;else if(of>d)of=d;return of;},ur=()=>{uh();if(sr&&cx)try{sv(sr.playbackRate,cR());}catch(_){sr.playbackRate.value=cR();}},sv=(p,v,t)=>p.setValueAtTime(v,t||cx.currentTime),st0=(p,v,t)=>p.setTargetAtTime(v,cx.currentTime,t||.015),rx0=()=>cx.state==="suspended"&&cx.resume().catch(()=>{}),nb=(c,q,d,w)=>{let n=mf(c.sampleRate*d),b=c.createBuffer(q,n,c.sampleRate);for(let k=0;k<q;k++){let a=b.getChannelData(k);for(let i=0;i<n;i++)a[i]=(M.random()*2-1)*M.pow(1-i/n,w);}return b;},C=()=>{let AC=self.AudioContext||self.webkitAudioContext;if(!AC)return 0;if(!cx||cx.state==="closed"){cx=new AC();let mk=(tp,fq,q)=>{let f=cx.createBiquadFilter();f.type=tp;f.frequency.value=fq;if(q)f.Q.value=q;return f;};xF=mk("lowpass",22e3,.707);bF=mk("lowshelf",95);mF=mk("peaking",2800,.9);hF=mk("highshelf",6000);dG=cx.createGain();wG=cx.createGain();let cv=cx.createConvolver(),cm=cx.createDynamicsCompressor();cm.threshold.value=-1.5;cm.knee.value=3;cm.ratio.value=4;cm.attack.value=.003;cm.release.value=.2;cv.buffer=nb(cx,2,1.3,2.8);an=cx.createAnalyser();an.fftSize=64;an.smoothingTimeConstant=.72;fd=new Uint8Array(32);wd=new Uint8Array(64);pwd=new Uint8Array(64);xF.connect(bF);bF.connect(mF);mF.connect(hF);hF.connect(dG);hF.connect(cv);cv.connect(wG);if(cx.createStereoPanner){pn=cx.createStereoPanner();dG.connect(pn);wG.connect(pn);pn.connect(cm);}else{pn=0;dG.connect(cm);wG.connect(cm);}cm.connect(an);an.connect(cx.destination);af();}rx0();return cx;},af=()=>{sy();let p=FX[fx];fxR=p[1];if(cx&&bF){[bF.gain,mF.gain,hF.gain,dG.gain,wG.gain].forEach((n,i)=>sv(n,p[i+2]));if(pn&&fx!=="8d")sv(pn.pan,0);}ur();},xy=(nx,ny)=>{if(!xF||!cx){xyT="";return;}let l0=nx<.5,fr=l0?260*M.pow(18e3/260,cl(nx*2,0,1)):60*M.pow(4200/60,cl((nx-.5)*2,0,1));xF.type=l0?"lowpass":"highpass";st0(xF.frequency,fr);st0(xF.Q,1+(1-ny)*9);xyT=(l0?"LPF ":"HPF ")+(fr>=1e3?(fr/1e3).toFixed(1)+"K":mr(fr));uh();},cx1=()=>{xyT="";if(xF&&cx){xF.type="lowpass";st0(xF.frequency,22e3,.04);st0(xF.Q,.707,.04);}uh();},rc=()=>vz.getBoundingClientRect(),F=(a,b,c,d,s)=>{if(s)V.fillStyle=s;V.fillRect(a,b,c,d);},L=(a,b,c,d,s,w)=>{V.beginPath();if(s)V.strokeStyle=s;if(w)V.lineWidth=w;V.moveTo(a,b);V.lineTo(c,d);V.stroke();},A=(x,y,r,s,w,f)=>{V.beginPath();V.arc(x,y,r,0,6.283);if(f){V.fillStyle=f;V.fill();}if(s){V.strokeStyle=s;if(w)V.lineWidth=w;V.stroke();}},P=(pts,f,s,w,z0)=>{V.beginPath();pts.forEach((p,i)=>i?V.lineTo(p[0],p[1]):V.moveTo(p[0],p[1]));if(z0)V.closePath();if(f){V.fillStyle=f;V.fill();}if(s){V.strokeStyle=s;if(w)V.lineWidth=w;V.stroke();}},rr=(x,y,w,h,r,f,s)=>{V.beginPath();V.moveTo(x+r,y);V.arcTo(x+w,y,x+w,y+h,r);V.arcTo(x+w,y+h,x,y+h,r);V.arcTo(x,y+h,x,y,r);V.arcTo(x,y,x+w,y,r);V.closePath();if(f){V.fillStyle=f;V.fill();}if(s){V.strokeStyle=s;V.lineWidth=1.2;V.stroke();}},W0=(t,x,y,c,s,al)=>{V.fillStyle=c;V.font=s+FM;V.textAlign=al||"left";V.textBaseline="middle";V.fillText(t,x,y);},rl=(rx,ry,ro,ri,ca)=>{V.save();V.translate(rx,ry);A(0,0,ca,"#94a3b840",1,"#151b24");A(0,0,mx(ri,ca-4),"#ffffff18",1);V.rotate(ang);A(0,0,ro,"#64748b80",1,"#e8edf5");for(let k=0;k<3;k++){V.save();V.rotate(k*2.094);F(-2.5,ri+1.5,5,ro-ri-3,"#1b212c");V.restore();}A(0,0,ri+1,0,0,"#2a3240");A(0,0,ri-1,0,0,"#0d1016");for(let k=0;k<6;k++){let a=k*1.047;F(M.cos(a)*(ri-2.5)-1.5,M.sin(a)*(ri-2.5)-1.5,3,3,L0);}A(0,0,4,0,0,"#94a3b8");A(0,0,1.8,0,0,"#1e232c");V.restore();},fit=(t,z0,f)=>{t=String(t||"");if(z0<=0)return"";V.font=f+FM;if(V.measureText(t).width<=z0)return t;let s=t;while(s.length>1&&V.measureText(s+"..").width>z0)s=s.slice(0,-1);return s+"..";},dr=now=>{if(!V)return;let r=rc();dp=mn(2,devicePixelRatio||1);vW=cl(mr(r.width)||308,220,420);vH=cl(mr(r.height)||194,120,240);let w=mr(vW*dp),h=mr(vH*dp);if(vz.width!==w||vz.height!==h){vz.width=w;vz.height=h;}let dt=ld?mn(.1,(now-ld)/1e3):.016;ld=now;V.save();V.scale(dp,dp);let be=0;if(ply&&an&&fd){if(wd&&pwd)pwd.set(wd);an.getByteFrequencyData(fd);an.getByteTimeDomainData(wd);for(let i=0;i<8;i++)be+=fd[i]||0;be/=2040;vu+=(be-vu)*.38;if(pn&&fx==="8d")pn.pan.value=M.sin(now*.0012)*.92;}else vu=mx(0,vu-dt*2.2);uv(vu);if(ply)ang+=dt*cR()*2.1;F(0,0,vW,vH,B0);if(vm==="vinyl"){let g=V.createRadialGradient(vW*.5,vH*.5,18,vW*.5,vH*.5,vW*.7);g.addColorStop(0,"#161d29");g.addColorStop(1,"#080b10");F(0,0,vW,vH,g);let cw=mn(vW-18,292),ch=mn(vH-14,mr(cw/1.62)),x=mr((vW-cw)/2),y=mr((vH-ch)/2);rr(x,y,cw,ch,7,"#1d2636","#a8d0e444");rr(x+5,y+5,cw-10,ch-26,4,0,"#ffffff18");F(x+14,y+ch-22,cw-28,1.5,CFG.pri+"66");[x+8,x+cw-8].forEach(px=>[y+8,y+ch-8].forEach(py=>A(px,py,1.8,0,0,"#090c12aa")));let X=x+11,Y=y+9,lw=cw-22;rr(X,Y,lw,38,2.5,CFG.lbl,"#9c9462");F(X,Y+24,lw,1,"#645c3a44");let t0=X+8;if(cO&&cI){V.drawImage(cI,X+4,Y+4,30,30);V.strokeStyle="#5d583a";V.strokeRect(X+4,Y+4,30,30);t0=X+40;}W0(fit(CFG.title,lw-(t0-X)-38,F1),t0,Y+13,"#141b26",F1);W0(fit((CFG.artist?CFG.artist+" · ":"")+CFG.meta,lw-(t0-X)-8,F2),t0,Y+31,"#435368",F2);rr(X+lw-19,Y+5,13,14,2,0,"#141b2688");W0("A",X+lw-12.5,Y+12,"#141b26","800 9","center");let d=du(),pr=d>0?cl(of/d,0,1):.28,ry=y+94,rx1=x+cw*.31,rx2=x+cw*.69,ro=22,ri=11;rr(rx1-ro-4,ry-ro-4,rx2-rx1+ro*2+8,ro*2+8,5,"#0a0d13aa","#9bc3da38");L(x+cw*.5-12,ry,x+cw*.5+12,ry,"#9bc3da38",1);[-10,-5,0,5,10].forEach(q=>L(x+cw*.5+q,ry-(q?2:4),x+cw*.5+q,ry+(q?2:4),"#9bc3da44",1));let c1=37-pr*12,c2=25+pr*12;rl(rx1,ry,ro,ri,c1);rl(rx2,ry,ro,ri,c2);P([[rx1-c1+1,ry+6],[x+cw*.22,y+ch-10],[x+cw*.78,y+ch-10],[rx2+c2-1,ry+6]],0,"#0a0d12",1.8);P([[x+36,y+ch],[x+44,y+ch-21],[x+cw-44,y+ch-21],[x+cw-36,y+ch]],"#2d3a4f99","#c8e8f847",1.2,1);[62,cw-62].forEach(k=>A(x+k,y+ch-11,4,0,0,B0));A(x+cw*.5,y+ch-11,3,0,0,B0);[48,cw-48].forEach(k=>A(x+k,y+ch-10,2.2,L0,1,B0));if(sR!==1){rr(vW-92,6,86,18,2,"#0b0d12e0",CFG.pri);W0("SCR "+cR().toFixed(2)+"X",vW-49,15,"#fef08a",F3,"center");}}else{for(let y=24;y<vH;y+=28)L(0,y,vW,y,"#5c8ca81a",1);if(vm==="bars"){let cn=24,gp=3,bw=(vW-20-gp*(cn-1))/cn,bs=vH-12,mH=vH-36,sh=mH/16;for(let i=0;i<cn;i++){let v=ply&&fd?fd[i]/255:.05;pk[i]=mx(v,pk[i]-dt*.6);let x=10+i*(bw+gp),sg=mx(1,mr(v*16));for(let s=0;s<sg;s++)F(x,bs-(s+1)*sh+1.5,bw,mx(2,sh-2.2),s>12?CFG.sec:s>9?CFG.acc:CFG.pri);F(x,mx(18,bs-pk[i]*mH-2),bw,2,L1);}}else{for(let x=20;x<vW;x+=28)L(x,0,x,vH);let ln=ply&&wd?wd.length:32,wT=(ar,c0,lw)=>{V.beginPath();V.lineWidth=lw;V.strokeStyle=c0;for(let i=0;i<ln;i++){let x=(i/(ln-1))*vW,v=ar?(ar[i]-128)/128:0,y=vH*.5+v*(vH*.36);i?V.lineTo(x,y):V.moveTo(x,y);}V.stroke();};if(ply&&pwd)wT(pwd,CFG.sec+"73",1.4);wT(ply?wd:0,CFG.pri,2.2);}}if(xyT&&pd){L(lx,0,lx,vH,"#e2e8f059",1);L(0,ly,vW,ly);A(lx,ly,7,L1,1.5);}P([[0,0],[vW*.48,0],[vW*.16,vH],[0,vH]],"rgba(255,255,255,.03)",0,0,1);if(vm!=="vinyl"||xyT){rr(vW-78,6,72,18,2,"#0b0d12db","#3a4252");W0(xyT||VN[vm],vW-42,15,xyT?"#fbbf24":L0,F3,"center");}V.restore();},d0=()=>dr(performance.now()),stp=()=>{if(raf){cancelAnimationFrame(raf);raf=0;}if(sr){let s=sr;sr=0;try{s.onended=null;s.stop(0);s.disconnect();}catch(_){}}},tk0=n=>{if(ply&&bf&&cx)uu(sy());dr(n);if(ply||vu>.01)raf=requestAnimationFrame(tk0);else raf=0;},ga=pos=>{if(!bf||!cx)return;stp();let d=du(),k=cl(pos||0,0,mx(0,d-.01)),my=++tk,n=cx.createBufferSource();n.buffer=bf;n.loop=lpO;n.playbackRate.value=cR();n.connect(xF);sr=n;of=k;rm=cx.currentTime;n.onended=()=>{if(!ply||my!==tk||sr!==n)return;ss(0,"||");of=0;sr=0;uu(0);d0();pk1();};rx0();n.start(0,k);ss(1,">>");uh();pk1();},ps=()=>{if(!ply)return;sy();tk++;stp();ss(0,"||");uu(of);d0();pk1();},go=rs=>{if(!by&&!bf){if(!CFG.b64){ss(0,"!!","NO TAPE");return;}try{by=b8(CFG.b64);CFG.b64="";}catch(_){ss(0,"!!","BAD DATA");return;}}if(!rs&&ply){ps();return;}let c=C();if(!c){ss(0,"!!","NO AUDIO");return;}if(rs)of=0;if(bf){ga(of);return;}let my=++tk;ss(0,"..","LOADING");dd(c,by.buffer.slice(0)).then(b=>{if(my!==tk)return;bf=b;by=0;uu(of);ga(of);}).catch(()=>{if(my!==tk)return;ss(0,"!!","ERR:"+CFG.mime);});},sk0=p=>{of=cl(p,0,mx(0,du()-.01));if(ply)ga(of);else{uu(of);d0();}},jm=d=>{if(!bf){go(0);return;}sk0((ply?sy():of)+d);},cy=()=>{vi=(vi+1)%%VM.length;vm=VM[vi];uh();d0();};pl.onclick=()=>go(0);G("bk").onclick=()=>jm(-5);G("fw").onclick=()=>jm(5);G("lcd").onclick=()=>go(1);vb.onclick=cy;lp.onclick=()=>{lpO=!lpO;if(sr)sr.loop=lpO;uh();};fb.onclick=()=>{fi=(fi+1)%%FXS.length;fx=FXS[fi];af();};sc.oninput=()=>{sk=1;if(bf)uu(sc.value/1e3*du());};sc.onchange=()=>{sk=0;if(bf)sk0(sc.value/1e3*du());};on(vz,"pointerdown",e=>{e.preventDefault();try{vz.setPointerCapture(e.pointerId);}catch(_){}let r=rc();pd=1;pm=0;lx=e.clientX-r.left;ly=e.clientY-r.top;if(vm==="vinyl"&&ply){sy();sR=.55;ur();}});on(vz,"pointermove",e=>{if(!pd)return;let r=rc(),rw=mx(1,r.width),rh=mx(1,r.height),xp=e.clientX-r.left,yp=e.clientY-r.top;pm+=M.hypot(xp-lx,yp-ly);lx=xp;ly=yp;if(pm>=6){if(vm==="vinyl"&&ply){sy();sR=cl(1+(xp/rw-.5)*1.2,.35,1.65);ur();}else if(vm!=="vinyl"&&ply)xy(cl(xp/rw,0,1),cl(yp/rh,0,1));pk1();}});let ep=()=>{if(!pd)return;pd=0;if(sR!==1){sy();sR=1;ur();}cx1();if(pm<8)cy();else if(!ply)d0();};["pointerup","pointercancel"].forEach(v=>on(vz,v,ep));on(D,"visibilitychange",()=>{if(D.hidden){if(ply)ps();if(cx&&cx.state==="running")cx.suspend().catch(()=>{});}});%son(D,"contextmenu",e=>e.preventDefault());uh();if(CFG.b64)ss(0,"||");else ss(0,"||","NO TAPE");d0();})();
</script></body></html>`,
		theme.Primary, theme.Secondary, theme.Accent, theme.LabelBG,
		f4Class, padsToggleBtn, padsDrawerHTML,
		titleJS, artistJS, b64JS, mimeJS, metaJS, coverJS,
		EscapeJSString(theme.Primary), EscapeJSString(theme.Secondary), EscapeJSString(theme.Accent), EscapeJSString(theme.LabelBG),
		padJS,
	)
}
