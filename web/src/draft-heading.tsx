import { useLayoutEffect, useState } from 'preact/hooks';
import { debugTime } from './route.js';

function useHarborHour() {
  const fixed = debugTime();
  const [hour, setHour] = useState(() => new Date().getHours());
  useLayoutEffect(() => {
    if (fixed !== null) return;
    let timer: number;
    const refresh = () => {
      window.clearTimeout(timer);
      if (document.hidden) return;
      const now = new Date();
      setHour(now.getHours());
      // Read the clock again after sleep or a clock change. The offset can include minutes.
      const elapsed = (now.getMinutes() * 60 + now.getSeconds()) * 1000 + now.getMilliseconds();
      timer = window.setTimeout(refresh, 3600000 - elapsed);
    };
    refresh();
    document.addEventListener('visibilitychange', refresh);
    window.addEventListener('focus', refresh);
    return () => {
      window.clearTimeout(timer);
      document.removeEventListener('visibilitychange', refresh);
      window.removeEventListener('focus', refresh);
    };
  }, [fixed]);
  return fixed === null ? hour : Number(fixed);
}

function mix(a: string, b: string, amount: number) {
  if (amount === 0) return a;
  if (amount === 1) return b;
  return `color-mix(in srgb, ${a}, ${b} ${amount * 100}%)`;
}

export function DraftHeading() {
  const hour = useHarborHour();
  const morning = hour < 12;
  const moon = hour < 6 || hour > 18;
  const angle = hour * Math.PI / 12;
  const elevation = -Math.cos(angle);
  const daylight = Math.min(1, Math.max(0, .5 + elevation * 1.5));
  const night = 1 - daylight;
  const twilight = Math.max(0, 1 - Math.abs(elevation) * (elevation > 0 ? 1.24 : 1.75));
  // Both arcs start on the left. The reflection follows the same horizontal position.
  const travel = moon ? (hour + 6) % 24 : hour - 6;
  const x = 325 + 76 * travel / 12;
  const y = 108 - 56 * Math.abs(elevation);

  function tone(day: string, dark: string, dusk: string) {
    const midnight = mix(dark, '#242154', .16 * Math.max(0, -elevation));
    const noon = mix(day, morning ? '#aee9f4' : '#ffcf99', .12 * Math.abs(Math.sin(angle)));
    const horizon = mix(dusk, morning ? '#ffcede' : '#ff7f43', .19);
    return mix(mix(midnight, noon, daylight), horizon, twilight * .91);
  }
  function tint(color: string, strength: number) {
    const warm = mix(color, morning ? '#ffb69a' : '#ff916e', .34 * twilight * strength);
    const shade = night * (.51 - .18 * twilight) * strength;
    return `light-dark(${mix(warm, '#222853', shade)}, ${mix(warm, '#222853', shade + .056)})`;
  }
  const sky = tone('#96d4f6', '#263667', morning ? '#dcaece' : '#8262ac');
  const horizon = tone('#e3f5fc', '#73669f', morning ? '#ffdfab' : '#ff9d53');
  const disk = tone('#ffbd55', '#fff3cc', morning ? '#ff9663' : '#ff7650');
  const near = tone('#3b628d', '#26324d', '#5d537b');
  const rock = tone('#244773', '#10192d', '#393861');
  return <div class="land" aria-hidden="true"><svg viewBox="0 0 640 202" xmlns="http://www.w3.org/2000/svg">
    <defs>
      <linearGradient id="sky" x2="0" y2="1">
        <stop stop-color="var(--workspace)"/>
        <stop offset=".5" stop-color={`light-dark(${mix('var(--workspace)', sky, .66)}, ${mix('var(--workspace)', sky, .85)})`}/>
        <stop offset="1" stop-color={horizon}/>
      </linearGradient>
      <linearGradient id="water" x2="0" y2="1">
        <stop stop-color={tone('#87c8e4', '#324879', '#edb7a2')}/><stop offset="1" stop-color="var(--workspace)"/>
      </linearGradient>
      <linearGradient id="beam">
        <stop stop-color="#fff0a9"/><stop offset="1" stop-color="#fff0a9" stop-opacity="0"/>
      </linearGradient>
      <radialGradient id="halo">
        <stop stop-color={disk} stop-opacity=".78"/><stop offset="1" stop-color={disk} stop-opacity="0"/>
      </radialGradient>
      <radialGradient id="lamp">
        <stop stop-color="#ffda88" stop-opacity=".78"/><stop offset="1" stop-color="#ffda88" stop-opacity="0"/>
      </radialGradient>
      <path id="pine" d="M0 0l-3 10 2-1-4 7 3-1-5 9H7l-5-9 3 1-4-7 2 1Z"/>
    </defs>
    <path fill="url(#sky)" d="M0 0h640v127H0z"/>
    <g opacity={night} stroke="#fff" stroke-linecap="round">
      <path stroke-width="2" d="M45 62h0M81 48h0M112 29h0M132 69h0M167 37h0M190 47h0M221 25h0M254 51h0M274 78h0M301 43h0M320 29h0M343 87h0M387 26h0M432 48h0M450 33h0M471 63h0M493 46h0M548 31h0M580 59h0"/>
      <path d="M112 48h5m-2.5 -3v6M246 35h4m-2 -2v4M293 61h5m-2.5 -3v6M508 29h6m-3 -4v8"/>
    </g>
    <g transform={`translate(${x} ${y})`}>
      <circle r="49.5" fill="url(#halo)"/>
      <circle r="30" fill={disk}/>
      {moon && <g opacity={night} fill="#c5babb">
        <circle cx="-13" r="6.3" opacity=".42"/><circle cx="6" cy="15" r="4" opacity=".53"/><circle cx="11" cy="-8" r="2.7" opacity=".46"/>
      </g>}
    </g>
    <path d="M201 71L444 46V85Z" fill="url(#beam)" opacity={night * .22}/>
    <circle cx="201" cy="71" r="28" fill="url(#lamp)" opacity={night}/>
    <path fill={mix('#9598c0', '#fffafa', .15 + .85 * daylight)} d="M255 97h113l-35-4-10-4-14 1-22 4ZM420 82h90l-11-4-19-4-12 1-13 4Z"/>
    <path fill={tone('#a4bcd1', '#565779', '#c499a5')} d="M0 85l69 7 36-4 38 9 39-1 45 12 59 4 29 8 34 4-349 9ZM384 123l38-7 26-13 18 2 29-11 27-3 51-23 67-8v70Z"/>
    <path fill={tone('#7293b5', '#343e61', '#946f89')} d="M0 77l54 14 38 1 53 14 28-2 67 11 33 9H0Zm412 50 54-13 11-7 13 1 29-7 25-14 27-2 69-15v65Z"/>
    <path fill="url(#water)" d="M0 124h640v78H0z"/>
    <path fill={near} d="M0 98l76 7 36 11 25-1 34 6 22 7 24 1 20 6H0ZM441 133l29-7 43-12 26-17 3-8 12 1 41-17 45-3v66Z"/>
    <g fill={near}><use href="#pine" x="509" y="94"/><use href="#pine" x="519" y="85"/><use href="#pine" x="528" y="86"/><use href="#pine" x="543" y="71"/><use href="#pine" x="559" y="72"/></g>
    <g fill={rock}><use href="#pine" x="56" y="100"/><use href="#pine" x="65" y="94"/><use href="#pine" x="77" y="105"/><use href="#pine" x="109" y="110"/><use href="#pine" x="91" y="102"/><use href="#pine" x="129" y="111"/><use href="#pine" x="138" y="106"/><use href="#pine" x="227" y="106"/><use href="#pine" x="237" y="113"/></g>
    <path fill={tint('#fff9ea', .68)} stroke="#304966" stroke-width="2" d="M190 129l5-53h13l5 53z"/>
    <path fill={tint('#8bacc1', 1)} d="M202 77h5l5 52h-10Z"/><path fill={tint('#ed6544', .6)} d="M193 91h16l1 10h-18z"/>
    <path d="M197 66h9v10h-9z" fill="#ffd990" stroke="#23416b" stroke-width="2"/><path fill="#294869" d="m190 67 11-9 12 9zM189 75h25v4h-25zM200 55h2v6h-2zM199 114h5v14h-5z"/>
    <path fill={rock} d="M0 107l75 12 27 13 38-7 12-4 26 5 21-4 20 6 17-2 28 11 19 17 23 8H0ZM640 102l-45 11-11 8-23 4-8 9-28 6-10 9-42 13-17 10h184Z"/>
    <path fill={mix('#ffdaad', '#fdf6bd', daylight)} transform={`translate(${x - 369})`} d="M343 126h53l-40 4h32l-11 3h-23l14-3-27-1Zm2 11h42l-31 2zm10 6h27l-9 2h-20zm-7 7h26l-14 2z"/>
    <path stroke={mix('#6e85b9', '#fff9e8', daylight)} fill="none" stroke-width="1.6" d="M24 163h157m38 1h76m-164 9h15m120 1h47m-43-28h34m-13-10h48m57 1h35m-13 7h74m-27-3h38m-83 14h40m14 9h77m-155 3h32m-111-8h32m-8 20h66m-160 7h48"/>
    <path transform={`translate(${248 + 22 * Math.sin(angle)} 65) scale(.95) rotate(-6)`}
      stroke={night > .42 ? '#fff9ea' : tone('#23466a', '#172345', '#51406c')} opacity={daylight}
      stroke-width="1.9" stroke-linecap="round" fill="none" d="M0 6q7 -2 12 4q1 -6 9 -7m7 -12q5 0 8 4q2 -5 7 -5m-7 27q4 -1 8 3q2 -5 6 -5"/>
    <circle cx="201" cy="71" r="14" fill="url(#lamp)" opacity={night}/>
  </svg></div>;
}
