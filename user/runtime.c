/* Freestanding compiler support. No allocation, hosted libc or kernel access. */
typedef unsigned long size_t;
void *memcpy(void *out,const void *in,size_t n) {unsigned char*d=out;const unsigned char*s=in;for(size_t i=0;i<n;i++)d[i]=s[i];return out;}
void *memset(void *out,int value,size_t n) {unsigned char*d=out;for(size_t i=0;i<n;i++)d[i]=(unsigned char)value;return out;}
void *memmove(void *out,const void *in,size_t n) {unsigned char*d=out;const unsigned char*s=in;if(d<s) {for(size_t i=0;i<n;i++)d[i]=s[i];} else {while(n){n--;d[n]=s[n];}}return out;}
