export function DraftHeading() {
  return <>
    <div class="land" aria-hidden="true"><svg viewBox="0 0 640 202" xmlns="http://www.w3.org/2000/svg">
    <defs>
    <linearGradient id="sky" x2="0" y2="1"><stop class="skyA"/><stop offset=".42" class="skyA"/><stop offset="1" class="skyB"/></linearGradient>
    <linearGradient id="water" x2="0" y2="1"><stop class="waterA"/><stop offset="1" class="waterB"/></linearGradient>
    <linearGradient id="fade" x2="0" y2="1"><stop offset=".7" stop-color="#fff"/><stop offset="1" stop-color="#fff" stop-opacity="0"/></linearGradient>
    <mask id="landmask"><path fill="url(#fade)" d="M0 0h640v202H0z"/></mask>
    <path id="pine" d="M0 0l-3 10 2-1-4 7 3-1-5 9H7l-5-9 3 1-4-7 2 1Z"/>
    </defs>
    <g mask="url(#landmask)">
    <path fill="url(#sky)" d="M0 0h640v127H0z"/>
    <circle class="sun" cx="369" cy="94" r="32"/>
    <path class="cloud" d="M255 97h113l-35-4-10-4-14 1-22 4ZM420 82h90l-11-4-19-4-12 1-13 4Z"/>
    <path class="far" d="M0 85l69 7 36-4 38 9 39-1 45 12 59 4 29 8 34 4-349 9ZM384 123l38-7 26-13 18 2 29-11 27-3 51-23 67-8v70Z"/>
    <path class="mid" d="M0 77l54 14 38 1 53 14 28-2 67 11 33 9H0Zm412 50 54-13 11-7 13 1 29-7 25-14 27-2 69-15v65Z"/>
    <path fill="url(#water)" d="M0 124h640v78H0z"/>
    <path class="near" d="M0 98l76 7 36 11 25-1 34 6 22 7 24 1 20 6H0ZM441 133l29-7 43-12 26-17 3-8 12 1 41-17 45-3v66Z"/>
    <g class="near"><use href="#pine" x="509" y="94"/><use href="#pine" x="519" y="85"/><use href="#pine" x="528" y="86"/><use href="#pine" x="543" y="71"/><use href="#pine" x="559" y="72"/></g>
    <g class="rock"><use href="#pine" x="56" y="100"/><use href="#pine" x="65" y="94"/><use href="#pine" x="77" y="105"/><use href="#pine" x="109" y="110"/><use href="#pine" x="91" y="102"/><use href="#pine" x="129" y="111"/><use href="#pine" x="138" y="106"/><use href="#pine" x="227" y="106"/><use href="#pine" x="237" y="113"/></g>
    <path fill="#fff9e9" stroke="#304966" stroke-width="2" d="M167 131V110h29v21ZM190 129l5-53h13l5 53z"/>
    <path fill="#8bacc1" d="M202 77h5l5 52h-10Z"/><path fill="#e47756" d="M193 91h16l1 10h-18zM161 111l14-13h15l5 13z"/>
    <path d="M197 66h9v10h-9z" fill="#ffd990" stroke="#23416b" stroke-width="2"/><path fill="#294869" d="m190 67 11-9 12 9zM189 75h25v4h-25zM200 55h2v6h-2zM199 114h5v14h-5zM174 116h5v10h-5z"/>
    <path class="rock" d="M0 107l75 12 27 13 38-7 12-4 26 5 21-4 20 6 17-2 28 11 19 17 23 8H0ZM640 102l-45 11-11 8-23 4-8 9-28 6-10 9-42 13-17 10h184Z"/>
    <path fill="#ffd9a9" d="M343 126h53l-40 4h32l-11 3h-23l14-3-27-1Zm2 11h42l-31 2zm10 6h27l-9 2h-20zm-7 7h26l-14 2z"/>
    <path class="glint" fill="none" stroke-width="1.6" d="M24 163h157m38 1h76m-164 9h15m120 1h47m-43-28h34m-13-10h48m57 1h35m-13 7h74m-27-3h38m-83 14h40m14 9h77m-155 3h32m-111-8h32m-8 20h66m-160 7h48"/>
    <path class="birds" stroke-width="1.8" stroke-linecap="round" fill="none" d="M267 70q7-1 10 4 2-6 10-7m8-14q5 0 8 3 1-4 6-6m-2 28q5-1 7 3 3-4 6-4"/>
    </g></svg></div>
  </>;
}
