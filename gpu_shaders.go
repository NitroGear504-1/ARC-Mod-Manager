// SPDX-License-Identifier: GPL-3.0-only

package main

// ARC's preview shader. Camera basis is identical to the software rasterizer.
// Flip Y at projection so readback is already in top-down canvas order.
const arcVertex = `#version 330 core
layout(location=0) in vec3 position;
layout(location=1) in vec3 normal;
layout(location=2) in vec2 uv;
layout(location=3) in vec4 tangent;
layout(location=4) in vec4 worldX;
layout(location=5) in vec4 worldY;
layout(location=6) in vec4 worldZ;
layout(location=7) in float lightTile;
out vec2 lightCoord;
uniform vec4 params[15];
out vec2 coord;
out vec3 stagePos;
out vec3 sunClip;
out vec3 N;
out vec4 T;
out float illumination;
float lighting(vec3 n) {
    float diffuse = params[7].w>.5 ? params[8].w : 1.;
    float b = .38 + .62*diffuse*max(0.,dot(n,params[4].xyz))
                   + .18*max(0.,dot(n,vec3(-.93,-.116,.349)));
    float gain = params[4].w;
    return b*(gain-.6*max(0.,gain-1.)*min(1.,b));
}
void main() {
    mat3 basis = transpose(mat3(params[0].xyz,params[1].xyz,params[2].xyz));
    vec3 pos = position;
    N = normal;
    T = tangent;
    if (params[3].w>.5) {
        mat3 linear = transpose(mat3(worldX.xyz,worldY.xyz,worldZ.xyz));
        pos = linear*pos + vec3(worldX.w,worldY.w,worldZ.w);
        N = transpose(inverse(linear))*normal;
        T = vec4(linear*tangent.xyz, tangent.w*sign(determinant(linear)));
    }
    stagePos = pos*params[5].w+params[5].xyz;
    vec3 sun = normalize(vec3(.366,.82,.44));
    vec3 right = normalize(cross(vec3(0,1,0),sun));
    vec3 rel = stagePos-params[14].xyz;
    sunClip = vec3(dot(rel,right)/24.,dot(rel,cross(sun,right))/24.,-dot(rel,sun)/160.);
    if (params[14].w<0.) {
        gl_Position = vec4(sunClip,1.);
        return;
    }
    vec3 eye = basis*(stagePos-params[3].xyz);
    float z = -eye.z;
    gl_Position = vec4(eye.x*params[0].w,-eye.y*params[1].w,z-2.*params[2].w,z);
    lightCoord = vec2(-1.);
    if (params[3].w>1.5 && lightTile>.5) {
        float i = lightTile-1.;
        vec2 cell = vec2(mod(i,48.),floor(i/48.));
        lightCoord = (cell*32.+.5+31.*clamp(tangent.xy,0.,1.))/1536.;
        if (params[3].w>2.5) {
            lightCoord = (vec2(mod(i,1536.),1504.+floor(i/1536.))+.5)/1536.;
        }
    }
    // Evaluate static surfaces before conversion to the camera basis.
    vec3 wn = length(N)>.0001 ? normalize(N) : vec3(0,1,0);
    N = basis*N;
    T = vec4(basis*T.xyz,T.w);
    coord = uv;
    if (params[7].x<-.5) {
        float diffuse = params[7].w>.5 ? params[8].w : 1.;
        float sky = .48+.12*wn.y;
        float key = .51*diffuse*max(0.,dot(wn,vec3(.366,.82,.44)));
        if (params[13].w>0. && params[3].w<.5) {
            sky *= 1.-.36*tangent.y;
            key *= 1.-.85*tangent.x;
        }
        illumination = params[4].w*(sky+key);
    } else {
        illumination = lighting(length(N)>.0001 ? normalize(N) : vec3(0,1,0));
    }
}`

const arcFragment = `#version 330 core
uniform vec4 params[15];
uniform sampler2D baseMap, normalMap, maskMap;
in vec2 coord;
in vec3 stagePos;
in vec3 sunClip;
uniform sampler2DShadow sunDepth;
in vec3 N;
in vec4 T;
in float illumination;
in vec2 lightCoord;
out vec4 result;
float bump(float x) { return 1./(1.+x*x*x*x); }
float studio(vec3 r) {
    float top = clamp((r.y-.25)/.6,0.,1.);
    return .06+.9*top*top+1.5*bump((r.x+.6)/.2)*clamp(r.y+.95,0.,1.)
           +.8*bump((r.x-.82)/.1)+.1*max(0.,r.z);
}
// Static geometry stores baked UVs in the tangent slot. Derive the
// world tangent frame from the original diffuse UVs instead. Taking
// derivatives after instancing also handles mirrored instances.
float surfaceLight() {
    vec3 dx = dFdx(stagePos), dy = dFdy(stagePos);
    vec2 u = dFdx(coord), v = dFdy(coord);
    vec2 xy = textureGrad(maskMap,coord,u,v).rg*2.-1.;
    vec3 n = mat3(params[0].xyz,params[1].xyz,params[2].xyz)*N;
    if (dot(n,n)<1e-8) return illumination;
    n = normalize(n);
    float det = u.x*v.y-u.y*v.x;
    if (abs(det)<1e-6*max(length(u)*length(v),1e-16)) return illumination;
    vec3 t = (dx*v.y-dy*u.y)*sign(det);
    t -= n*dot(n,t);
    if (dot(t,t)<1e-24) return illumination;
    t = normalize(t);
    vec3 b = cross(n,t)*sign(dot(cross(n,t),dy*u.x-dx*v.x)*det);
    if (dot(b,b)<.5) return illumination;
    vec3 perturbed = normalize(t*xy.x+b*xy.y+n*sqrt(max(.04,1.-dot(xy,xy))));
    vec3 sun = vec3(.366,.82,.44);
    float diffuse = params[7].w>.5 ? params[8].w : 1.;
    // Preserve vertex illumination for a flat map. Add only the change
    // in direct diffuse and a small sky term. Light maps are mixed later.
    float delta = .51*diffuse*(max(0.,dot(perturbed,sun))-max(0.,dot(n,sun)))
                  +.12*(perturbed.y-n.y);
    return max(0.,illumination+.68*params[4].w*delta);
}
float worldY(vec3 v) {
    return dot(v,vec3(params[0].y,params[1].y,params[2].y));
}
// Hardware bilinear depth comparisons plus four offset taps. Fade
// the footprint so there is no hard rectangle at the edge of the map.
float visibility() {
    if (params[14].w<=0.) return 1.;
    vec3 p = sunClip*.5+.5;
    // The four comparison taps move along the receiving plane.
    // A bias based on a screen pixel shrinks as the camera zooms in
    // and leaves stripes even on an untextured horizontal surface.
    vec3 plane = cross(dFdx(p),dFdy(p));
    float edge = max(max(abs(sunClip.x),abs(sunClip.y)),abs(sunClip.z));
    if (edge>=1.) return 1.;
    vec2 texel = 1./vec2(textureSize(sunDepth,0));
    vec2 dz = vec2(0.);
    if (abs(plane.z)>1e-16) {
        dz = clamp(-plane.xy*texel/plane.z,vec2(-.00025),vec2(.00025));
    }
    // Cover the bilinear footprint of each comparison, with a small
    // depth tolerance. Cap the offset near grazing incidence.
    p.z -= .000012 + min(.00036,abs(dz.x)+abs(dz.y));
    vec3 x = .72*vec3(texel.x,0.,dz.x);
    vec3 y = .72*vec3(0.,texel.y,dz.y);
    float v = textureLod(sunDepth,p+x+y,0.)
            + textureLod(sunDepth,p-x-y,0.)
            + textureLod(sunDepth,p+x-y,0.)
            + textureLod(sunDepth,p-x+y,0.);
    return mix(.25*v,1.,smoothstep(.73,1.,edge));
}
void main() {
    if (params[14].w<0.) return;
    if (params[7].y>.5) {
        result = vec4(.435,.89,1.,params[7].z);
        return;
    }
    float lit = visibility();
    vec4 albedo = params[6].x>.5 ? texture(baseMap,coord) : vec4(vec3(184,189,199)/255.,1.);
    if (params[7].x < -1.5 && params[6].z>.5) {
        vec2 local = coord*params[9].xy+params[9].zw;
        vec2 border = min(local,1.-local);
        float fade = smoothstep(.001,.04,min(border.x,border.y));
        // Three taps along the longer screen gradient retain distance
        // detail at grazing angles without requiring a driver extension.
        vec2 dx = dFdx(local), dy = dFdy(local);
        vec2 axis = dot(dx,dx)>dot(dy,dy) ? dx : dy;
        vec2 minorAxis = dot(dx,dx)>dot(dy,dy) ? dy : dx;
        float ratio = length(axis)/max(length(minorAxis),.000001);
        float stretch = smoothstep(1.4,3.5,ratio);
        vec2 grad = axis/(1.+2.*stretch);
        vec3 nearby = textureGrad(maskMap,local,grad,minorAxis).rgb;
        if (stretch>0. && fade>0.) {
            vec2 shift = axis*.32*stretch;
            vec3 sides = textureGrad(maskMap,local-shift,grad,minorAxis).rgb
                       + textureGrad(maskMap,local+shift,grad,minorAxis).rgb;
            nearby = (nearby+sides)/3.;
        }
        // Fade before minification. Preserve the overview and HD page border.
        float footprint = length(fwidth(local)*vec2(textureSize(maskMap,0)));
        float closeUp = (1.-smoothstep(.22,1.1,footprint))*fade;
        if (closeUp>0.) {
            vec3 low = textureLod(maskMap,local,2.).rgb;
            // Sharpen the original texels in place. Tiling the whole
            // atlas at 6x and 12x repeated distant details across sand.
            nearby += .36*closeUp*clamp(nearby-low,vec3(-.055),vec3(.055));
        }
        albedo.rgb = mix(albedo.rgb,nearby,fade);
    }
    bool material = params[7].w>.5;
    if (material) albedo.rgb *= params[8].rgb;
    bool matched = params[11].w>0.;
    vec3 ambient = matched ? params[11].rgb : vec3(1.);
    if (params[7].x<.5) {
        vec3 light = vec3(illumination);
        if (params[7].x == -1. && params[6].z>.5 && params[3].w>.5) {
            light = vec3(surfaceLight());
        }
        if (lightCoord.x>=0. && params[6].y>.5) {
            // Sample only within this tile. Retain ambient fill because
            // the direct map alone does not contain indirect illumination.
            vec3 direct = textureLod(normalMap,lightCoord,0.).rgb;
            light = mix(light,params[4].w*(.46+.84*direct),params[3].w>2.5 ? .42 : .7);
        }
        // Preserve indirect fill and avoid double-darkening direct light maps.
        float cover = lightCoord.x>=0. ? (params[3].w>2.5 ? .31 : .16) : .43;
        vec3 color = albedo.rgb*light*ambient*(1.-cover*(1.-lit));
        if (params[7].x<-.5) {
            if (params[12].w>.001) {
                // A contact approximation in stage units. Fade above the
                // receiving plane and reject walls and the map-only view.
                vec3 q = (stagePos-params[12].xyz)/params[12].w;
                float floorWeight = smoothstep(.35,.85,abs(worldY(N)/max(.001,length(N))));
                float footprint = exp(-dot(q.xz,q.xz)*45.);
                vec2 tail = q.xz+vec2(.19,.23);
                float penumbra = exp(-7.*dot(tail,tail)-29.*pow(abs(dot(tail,vec2(.77,-.64))),2.));
                float contact = params[14].w>0. ? .21*footprint : .42*footprint+.23*penumbra;
                color *= 1.-contact*floorWeight*(1.-smoothstep(.015,.15,abs(q.y)));
            }
            if (params[13].w>.75 && params[12].w>0.) {
                float haze = .25*smoothstep(18.,450.,length(stagePos-params[3].xyz));
                color = mix(color,params[13].rgb*min(params[4].w,1.),haze);
            }
        }
        result = vec4(color,1.);
        return;
    }
    vec3 n = length(N)>.0001 ? normalize(N) : vec3(0,1,0);
    vec3 t = T.xyz-n*dot(n,T.xyz);
    if (params[6].y>.5 && dot(t,t)>.001) {
        vec2 xy = texture(normalMap,coord).rg*2.-1.;
        t = normalize(t);
        n = normalize(t*xy.x+cross(n,t)*(T.w<0.?-xy.y:xy.y)+n*sqrt(max(.05,1.-dot(xy,xy))));
    }
    if(n.z<0.) n = -n;
    float gloss = params[6].w>.5 ? .12+.75*albedo.a : .45;
    vec3 sun = params[4].xyz;
    float gain = params[4].w;
    float diffuse = material ? params[8].w : 1.;
    float b = .38+.62*diffuse*lit*max(0.,dot(n,sun))+.18*max(0.,dot(n,vec3(-.93,-.116,.349)));
    float light = b*(gain-.6*max(0.,gain-1.)*min(1.,b));
    vec3 r = reflect(vec3(0,0,-1),n);
    float edge = 1.-n.z;
    vec4 spec = material ? params[9] : vec4(1.,1.,1.,16.);
    float environment = matched ? mix(.08,1.05,smoothstep(-.3,.85,r.y)) : studio(r);
    if (params[13].w>0.) {
        // Reflect the world horizon, keeping the sky above the model
        // when the user orbits the camera.
        float sky = smoothstep(-.24,.78,worldY(r));
        environment = mix(.23,1.23,sky);
        light += (.105+.095*worldY(n))*gain;
        ambient *= mix(vec3(1.),params[13].rgb+.18,sky*.46);
    }
    vec3 mirror = spec.rgb*(environment*(.55+.45*edge*edge)+lit*pow(max(0.,dot(r,sun)),spec.w))*gloss*gain/1.5;
    vec3 col = albedo.rgb*(light+mirror)+(vec3(108,118,128)*mirror+vec3(32,58,72)*edge*edge*edge)/255.;
    col *= ambient;
    float glow = params[6].z>.5 ? clamp((texture(maskMap,coord).r*255.-30.)/225.,0.,1.) : 0.;
    vec3 emission = material ? params[10].rgb : vec3(1.);
    result = vec4(mix(col,vec3(215,245,255)/255.,glow*clamp(emission,0.,1.))
                  + glow*max(emission-1.,vec3(0.)),1.);
}`
