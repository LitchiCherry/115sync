import { useId } from 'react';

// Decorative only. The textual totals remain available at every width.
export default function StorageArt() {
  const id = useId().replace(/:/g, '');
  return (
    <svg className="cs-storage-art" aria-hidden="true" viewBox="0 0 230 190" fill="none">
      <defs>
        <linearGradient id={id+'case'} x2=".4" y2="1">
          <stop stopColor="#fffef5" /><stop offset="1" stopColor="#cfdbd6" />
        </linearGradient>
        <linearGradient id={id+'sky'} x2=".3" y2="1">
          <stop stopColor="#fff" /><stop offset="1" stopColor="#b7dcff" />
        </linearGradient>
      </defs>
      <ellipse cx="113" cy="162" rx="79" ry="13" fill="#154e35" opacity=".13"/>
      <g transform="rotate(-8 100 124)">
        <path d="M24 113Q20 106 29 98L82 55Q88 50 100 53L196 79Q206 82 206 92V124Q206 132 198 136L148 166Q144 169 132 167Z" fill="#829c93"/>
        <path d="M27 101 84 55Q89 51 99 53L199 80Q207 83 199 89L143 125Z" fill="#fffef5"/>
        <path d="M23 108Q23 97 35 99L138 120Q150 122 150 133V159Q150 171 137 168L34 147Q23 145 23 135Z" fill={'url(#'+id+'case)'}/>
        <path d="M34 115Q34 110 41 111L132 130Q139 131 139 137V151Q139 158 131 156L41 137Q34 135 34 129Z" fill="#1a3735"/>
        <path d="m46 122 44 9m-44-3 32 7" stroke="#55716c" strokeWidth="3" strokeLinecap="round"/>
        <circle cx="124" cy="143" r="5" fill="#a0c5a9"/>
        <path d="m165 134 26-16m-26 23 26-16" stroke="#57726d" strokeWidth="3" strokeLinecap="round"/>
      </g>
      <g transform="translate(68 8) rotate(7 66 46)">
        <path d="M34 91A26 26 0 0 1 28 40A39 39 0 0 1 103 34A29 29 0 0 1 106 91Z" fill="#81addc"/>
        <path d="M31 85A26 26 0 0 1 25 34A39 39 0 0 1 100 28A29 29 0 0 1 103 85Z" fill={'url(#'+id+'sky)'}/>
        <path d="M48 50a20 20 0 0 1 36-12l3 6m0-12v12H75m11 12a20 20 0 0 1-36 8l-3-6m0 12V58h12" stroke="#225fa5" strokeLinecap="round" strokeLinejoin="round" strokeWidth="6"/>
      </g>
      <path d="m43 32 4 13 13 4-13 4-4 13-4-13-13-4 13-4Z" fill="#ff703e"/>
      <circle cx="214" cy="67" r="5" fill="#fff"/>
    </svg>
  );
}
